import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import api from '@/utils/request'
import type {
  GenerationJob,
  GenerationJobKey,
  GenerationJobRecord,
  GenerationNotice,
  GenerationQueue,
} from '@/types/generationJob'

const STORAGE_KEY = 'lesstruct_generation_jobs'
const TICK_MS = 3000
const SLOW_TICK_MS = 10000

interface Waiter {
  resolve: (value: unknown) => void
  reject: (err: unknown) => void
}

interface PersistedJob {
  key: GenerationJobKey
  jobId: string
  startPath: string
}

const JOB_ID_PATTERN = /^[0-9a-f]{32}$/

const START_PATHS: Record<GenerationJobKey, RegExp> = {
  modgen: /^\/api\/v1\/modgen\/generate$/,
  themegen: /^\/api\/v1\/themegen\/generate$/,
  plugingen: /^\/api\/v1\/plugingen\/generate$/,
  'plugin-build': /^\/api\/v1\/plugingen\/projects\/[^/\s]+\/build$/,
}

const KIND_BY_KEY: Record<GenerationJobKey, string> = {
  modgen: 'module_generate',
  themegen: 'theme_generate',
  plugingen: 'plugin_generate',
  'plugin-build': 'plugin_build',
}

function isPersistedJob(value: unknown): value is PersistedJob {
  if (typeof value !== 'object' || value === null) return false
  const item = value as Partial<PersistedJob>
  if (typeof item.key !== 'string' || !(item.key in START_PATHS)) return false
  if (typeof item.jobId !== 'string' || !JOB_ID_PATTERN.test(item.jobId)) return false
  if (typeof item.startPath !== 'string') return false
  return START_PATHS[item.key as GenerationJobKey].test(item.startPath)
}

function readPersisted(): PersistedJob[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter(isPersistedJob).slice(0, 16)
  } catch {
    return []
  }
}

function errorInfoOf(err: unknown): GenerationJob['error'] {
  const carrier = err as { code?: string; details?: unknown } | null
  return {
    status: statusCodeOf(err) ?? 0,
    code: carrier?.code ?? '',
    message: err instanceof Error ? err.message : 'Generation failed',
    details: carrier?.details,
  }
}

interface JobFailureError extends Error {
  statusCode: number
  code?: string
  details?: unknown
}

function makeJobError(
  message: string,
  status: number,
  code?: string,
  details?: unknown,
): JobFailureError {
  const err = new Error(message) as JobFailureError
  err.name = 'ApiError'
  err.statusCode = status
  err.code = code
  err.details = details
  return err
}

function statusCodeOf(err: unknown): number | undefined {
  return (err as { statusCode?: number } | null)?.statusCode
}

function resultNameOf(job: GenerationJob): string | null {
  const result = job.result as
    | { project?: { name?: string }; theme?: { name?: string } }
    | undefined
  return result?.project?.name ?? result?.theme?.name ?? null
}

export const useGenerationJobsStore = defineStore('generationJobs', () => {
  const active = ref<Partial<Record<GenerationJobKey, GenerationJobRecord>>>({})
  const finished = ref<Partial<Record<GenerationJobKey, GenerationJob>>>({})
  const lost = ref<GenerationJobKey[]>([])
  const recent = ref<GenerationNotice | null>(null)

  const waiters = new Map<GenerationJobKey, Waiter>()
  let timer: ReturnType<typeof setInterval> | null = null
  let timerMs = 0
  let cursor = 0
  let baseTitle: string | null = null

  const activeRecords = computed(
    () => Object.values(active.value).filter(Boolean) as GenerationJobRecord[],
  )
  const isActive = computed(() => activeRecords.value.length > 0)
  const reconnecting = computed(() => activeRecords.value.some((r) => r.failures >= 5))

  function persist() {
    try {
      const items: PersistedJob[] = activeRecords.value.map((r) => ({
        key: r.key,
        jobId: r.jobId,
        startPath: r.startPath,
      }))
      if (items.length === 0) {
        localStorage.removeItem(STORAGE_KEY)
      } else {
        localStorage.setItem(STORAGE_KEY, JSON.stringify(items))
      }
    } catch {
      // storage unavailable (private browsing): tracking still works in-page
    }
  }

  function updateTitle() {
    if (typeof document === 'undefined') return
    if (activeRecords.value.length > 0) {
      if (baseTitle === null) baseTitle = document.title
      document.title = `Generating… — ${baseTitle}`
    } else if (baseTitle !== null) {
      document.title = baseTitle
      baseTitle = null
    }
  }

  function ensureTimer() {
    const wanted = reconnecting.value ? SLOW_TICK_MS : TICK_MS
    if (activeRecords.value.length === 0) {
      if (timer !== null) {
        clearInterval(timer)
        timer = null
        timerMs = 0
      }
      return
    }
    if (timer !== null && timerMs === wanted) return
    if (timer !== null) clearInterval(timer)
    timer = setInterval(() => {
      void tick()
    }, wanted)
    timerMs = wanted
  }

  function putRecord(record: GenerationJobRecord) {
    active.value = { ...active.value, [record.key]: record }
  }

  function dropRecord(key: GenerationJobKey) {
    const next = { ...active.value }
    delete next[key]
    active.value = next
  }

  function settle(key: GenerationJobKey, job: GenerationJob) {
    finished.value = { ...finished.value, [key]: job }
    recent.value = { key, job, resultName: resultNameOf(job), at: Date.now() }
    dropRecord(key)
    persist()
    updateTitle()
    ensureTimer()
    const waiter = waiters.get(key)
    if (waiter) {
      waiters.delete(key)
      if (job.state === 'succeeded') {
        waiter.resolve(job.result)
      } else if (job.error) {
        waiter.reject(
          makeJobError(job.error.message, job.error.status, job.error.code, job.error.details),
        )
      } else {
        waiter.reject(new Error('Generation failed'))
      }
    }
  }

  function markLost(key: GenerationJobKey, err: unknown) {
    if (!lost.value.includes(key)) {
      lost.value = [...lost.value, key]
    }
    dropRecord(key)
    persist()
    updateTitle()
    ensureTimer()
    const waiter = waiters.get(key)
    if (waiter) {
      waiters.delete(key)
      waiter.reject(err)
    }
  }

  async function tick() {
    const records = activeRecords.value
    if (records.length === 0) return
    const record = records[cursor % records.length]
    cursor++
    if (!record) return
    try {
      const response = await api.get<{
        data: { jobId: string; job: GenerationJob; queue?: GenerationQueue }
      }>(record.statusPath)
      const payload = response.data.data
      const job = payload.job
      putRecord({ ...record, job, queue: payload.queue ?? record.queue, failures: 0 })
      if (job.state === 'succeeded' || job.state === 'failed') {
        settle(record.key, job)
      } else if (job.state !== 'queued' && job.state !== 'running') {
        settle(record.key, {
          ...job,
          state: 'failed',
          error: job.error ?? {
            status: 500,
            code: 'generation_failed',
            message: `Unknown generation job state: ${job.state}`,
          },
        })
      }
    } catch (err) {
      const status = statusCodeOf(err)
      if (status === 404) {
        markLost(record.key, err)
        return
      }
      if (status === 401 || status === 403) {
        // The session or key no longer authorizes polling: surface it as a
        // failed job instead of dropping the record silently.
        const base: GenerationJob = record.job ?? {
          kind: KIND_BY_KEY[record.key],
          state: 'running',
          attempt: 0,
          createdAt: new Date().toISOString(),
          budgetSeconds: 0,
        }
        settle(record.key, { ...base, state: 'failed', stage: undefined, error: errorInfoOf(err) })
        return
      }
      const current = active.value[record.key]
      if (current) {
        putRecord({ ...current, failures: current.failures + 1 })
        ensureTimer()
      }
    }
  }

  /**
   * run posts to path asking for the asynchronous answer and resolves with
   * the final data payload. A server that answers 200 directly (older
   * version) resolves at once. A failed job rejects with an ApiError built
   * from the job's error, so callers keep their existing error handling.
   */
  async function run<T>(
    key: GenerationJobKey,
    path: string,
    body: Record<string, unknown>,
  ): Promise<T> {
    const cleared = { ...finished.value }
    delete cleared[key]
    finished.value = cleared
    const response = await api.post<{ data: unknown }>(path, body, {
      headers: { Prefer: 'respond-async' },
    })
    const payload = response.data.data as {
      jobId?: string
      state?: string
      queue?: GenerationQueue
      project?: unknown
      theme?: unknown
      installed?: unknown
    }
    const isAsync =
      payload &&
      typeof payload.jobId === 'string' &&
      payload.jobId.length > 0 &&
      typeof payload.state === 'string' &&
      !('project' in payload) &&
      !('theme' in payload) &&
      !('installed' in payload)
    if (!isAsync) {
      return payload as T
    }
    const jobId = payload.jobId as string
    putRecord({
      key,
      jobId,
      startPath: path,
      statusPath: `${path}/status/${jobId}`,
      job: null,
      queue: payload.queue ?? null,
      failures: 0,
    })
    lost.value = lost.value.filter((k) => k !== key)
    persist()
    updateTitle()
    ensureTimer()
    return new Promise<T>((resolve, reject) => {
      waiters.set(key, { resolve: resolve as (v: unknown) => void, reject })
    })
  }

  /** restore resumes tracking jobs persisted before a reload. */
  function restore() {
    try {
      for (const item of readPersisted()) {
        if (active.value[item.key]) continue
        putRecord({
          key: item.key,
          jobId: item.jobId,
          startPath: item.startPath,
          statusPath: `${item.startPath}/status/${item.jobId}`,
          job: null,
          queue: null,
          failures: 0,
        })
      }
      if (activeRecords.value.length > 0) {
        updateTitle()
        ensureTimer()
        void tick()
      }
    } catch {
      // A corrupt persisted state must never break the layout mount.
    }
  }

  return {
    active,
    finished,
    lost,
    recent,
    activeRecords,
    isActive,
    reconnecting,
    run,
    restore,
    tick,
  }
})
