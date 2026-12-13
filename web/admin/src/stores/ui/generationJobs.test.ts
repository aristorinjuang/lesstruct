import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useGenerationJobsStore } from './generationJobs'
import api from '@/utils/request'

vi.mock('@/utils/request', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    postWithTimeout: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
    download: vi.fn(),
  },
}))

function apiError(statusCode: number, message: string) {
  return Object.assign(new Error(message), { statusCode, code: 'x', details: undefined })
}

describe('Generation Jobs Store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    localStorage.clear()
    document.title = 'Lesstruct'
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('resolves at once on a direct 200 answer', async () => {
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { project: { name: 'forum' }, validation: { valid: true, findings: [] } } },
    } as never)

    const store = useGenerationJobsStore()
    const result = await store.run<{ project: { name: string } }>(
      'modgen',
      '/api/v1/modgen/generate',
      {
        description: 'A forum',
      },
    )

    expect(api.post).toHaveBeenCalledWith(
      '/api/v1/modgen/generate',
      { description: 'A forum' },
      {
        headers: { Prefer: 'respond-async' },
      },
    )
    expect(result.project.name).toBe('forum')
    expect(localStorage.getItem('lesstruct_generation_jobs')).toBeNull()
  })

  it('polls a 202 job to success, keeps its id, and restores the title', async () => {
    vi.useFakeTimers()
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { jobId: 'abc123', state: 'queued', queue: { running: 0, waiting: 1 } } },
    } as never)
    vi.mocked(api.get)
      .mockResolvedValueOnce({
        data: {
          data: {
            jobId: 'abc123',
            job: {
              kind: 'module_generate',
              state: 'running',
              stage: 'drafting',
              attempt: 0,
              createdAt: new Date().toISOString(),
              budgetSeconds: 300,
            },
            queue: { running: 1, waiting: 0 },
          },
        },
      } as never)
      .mockResolvedValueOnce({
        data: {
          data: {
            jobId: 'abc123',
            job: {
              kind: 'module_generate',
              state: 'succeeded',
              attempt: 0,
              createdAt: new Date().toISOString(),
              budgetSeconds: 300,
              result: { project: { name: 'forum' }, validation: { valid: true, findings: [] } },
            },
          },
        },
      } as never)

    const store = useGenerationJobsStore()
    const promise = store.run('modgen', '/api/v1/modgen/generate', { description: 'A forum' })
    await vi.advanceTimersByTimeAsync(0)

    expect(localStorage.getItem('lesstruct_generation_jobs')).toContain('abc123')
    expect(document.title).toContain('Generating…')

    await vi.advanceTimersByTimeAsync(3000)
    expect(store.active['modgen']?.job?.state).toBe('running')

    await vi.advanceTimersByTimeAsync(3000)
    const result = (await promise) as { project: { name: string } }
    expect(result.project.name).toBe('forum')
    expect(store.finished['modgen']?.state).toBe('succeeded')
    expect(localStorage.getItem('lesstruct_generation_jobs')).toBeNull()
    expect(document.title).toBe('Lesstruct')
    expect(store.recent?.resultName).toBe('forum')
  })

  it('rejects with the failed job details', async () => {
    vi.useFakeTimers()
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { jobId: 'abc123', state: 'queued' } },
    } as never)
    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        data: {
          jobId: 'abc123',
          job: {
            kind: 'module_generate',
            state: 'failed',
            attempt: 2,
            createdAt: new Date().toISOString(),
            budgetSeconds: 300,
            error: {
              status: 500,
              code: 'generation_failed',
              message: 'Failed to generate module',
              details: {
                valid: false,
                findings: [{ rule: 'r', severity: 'error', message: 'bad' }],
              },
            },
          },
        },
      },
    } as never)

    const store = useGenerationJobsStore()
    const promise = store.run('modgen', '/api/v1/modgen/generate', { description: 'x' })
    promise.catch(() => {})
    await vi.advanceTimersByTimeAsync(3000)
    await expect(promise).rejects.toMatchObject({
      message: 'Failed to generate module',
      statusCode: 500,
      code: 'generation_failed',
    })
    expect(store.finished['modgen']?.state).toBe('failed')
  })

  it('marks a 404 job as lost and clears its id', async () => {
    vi.useFakeTimers()
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { jobId: 'abc123', state: 'queued' } },
    } as never)
    vi.mocked(api.get).mockRejectedValue(apiError(404, 'Generation job not found'))

    const store = useGenerationJobsStore()
    const promise = store.run('modgen', '/api/v1/modgen/generate', { description: 'x' })
    promise.catch(() => {})
    await vi.advanceTimersByTimeAsync(3000)
    await expect(promise).rejects.toThrow('Generation job not found')
    expect(store.lost).toContain('modgen')
    expect(localStorage.getItem('lesstruct_generation_jobs')).toBeNull()
  })

  it('keeps polling after a transient error', async () => {
    vi.useFakeTimers()
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { jobId: 'abc123', state: 'queued' } },
    } as never)
    vi.mocked(api.get)
      .mockRejectedValueOnce(apiError(429, 'slow down'))
      .mockResolvedValueOnce({
        data: {
          data: {
            jobId: 'abc123',
            job: {
              kind: 'module_generate',
              state: 'succeeded',
              attempt: 0,
              createdAt: new Date().toISOString(),
              budgetSeconds: 300,
              result: { project: { name: 'forum' } },
            },
          },
        },
      } as never)

    const store = useGenerationJobsStore()
    const promise = store.run('modgen', '/api/v1/modgen/generate', { description: 'x' })
    await vi.advanceTimersByTimeAsync(3000)
    expect(store.active['modgen']).toBeTruthy()
    await vi.advanceTimersByTimeAsync(3000)
    await expect(promise).resolves.toMatchObject({ project: { name: 'forum' } })
  })

  it('restores persisted jobs and finishes them', async () => {
    vi.useFakeTimers()
    localStorage.setItem(
      'lesstruct_generation_jobs',
      JSON.stringify([
        {
          key: 'themegen',
          jobId: 'cf00cf00cf00cf00cf00cf00cf00cf00',
          startPath: '/api/v1/themegen/generate',
        },
      ]),
    )
    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        data: {
          jobId: 'cf00cf00cf00cf00cf00cf00cf00cf00',
          job: {
            kind: 'theme_generate',
            state: 'succeeded',
            attempt: 0,
            createdAt: new Date().toISOString(),
            budgetSeconds: 120,
            result: { theme: { name: 'midnight' } },
          },
        },
      },
    } as never)

    const store = useGenerationJobsStore()
    store.restore()
    expect(store.active['themegen']?.jobId).toBe('cf00cf00cf00cf00cf00cf00cf00cf00')
    await vi.advanceTimersByTimeAsync(0)
    expect(store.finished['themegen']?.state).toBe('succeeded')
  })

  it('polls one job per tick in turn', async () => {
    vi.useFakeTimers()
    localStorage.setItem(
      'lesstruct_generation_jobs',
      JSON.stringify([
        {
          key: 'modgen',
          jobId: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
          startPath: '/api/v1/modgen/generate',
        },
        {
          key: 'themegen',
          jobId: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
          startPath: '/api/v1/themegen/generate',
        },
      ]),
    )
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          jobId: 'x',
          job: {
            kind: 'k',
            state: 'running',
            attempt: 0,
            createdAt: new Date().toISOString(),
            budgetSeconds: 60,
          },
        },
      },
    } as never)

    const store = useGenerationJobsStore()
    store.restore()
    await vi.advanceTimersByTimeAsync(0)
    const afterRestore = vi.mocked(api.get).mock.calls.length
    await vi.advanceTimersByTimeAsync(3000)
    expect(vi.mocked(api.get).mock.calls.length).toBe(afterRestore + 1)
  })

  it('ignores malformed persisted entries without throwing', async () => {
    localStorage.setItem(
      'lesstruct_generation_jobs',
      JSON.stringify([
        null,
        'junk',
        {
          key: 'bogus',
          jobId: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
          startPath: '/api/v1/modgen/generate',
        },
        { key: 'modgen', jobId: 'not-hex', startPath: '/api/v1/modgen/generate' },
        {
          key: 'modgen',
          jobId: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
          startPath: '/api/v1/../../etc/passwd',
        },
        {
          key: 'plugin-build',
          jobId: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
          startPath: 'https://evil.example/x',
        },
        {
          key: 'themegen',
          jobId: 'cf00cf00cf00cf00cf00cf00cf00cf00',
          startPath: '/api/v1/themegen/generate',
        },
      ]),
    )
    vi.mocked(api.get).mockResolvedValue({
      data: {
        data: {
          jobId: 'cf00cf00cf00cf00cf00cf00cf00cf00',
          job: {
            kind: 'theme_generate',
            state: 'running',
            attempt: 0,
            createdAt: new Date().toISOString(),
            budgetSeconds: 120,
          },
        },
      },
    } as never)

    const store = useGenerationJobsStore()
    expect(() => store.restore()).not.toThrow()
    expect(Object.keys(store.active)).toEqual(['themegen'])
  })

  it('settles a 401 poll as a visible failure instead of dropping the job', async () => {
    vi.useFakeTimers()
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { jobId: 'abc123', state: 'queued' } },
    } as never)
    vi.mocked(api.get).mockRejectedValue(apiError(401, 'Session expired'))

    const store = useGenerationJobsStore()
    const promise = store.run('modgen', '/api/v1/modgen/generate', { description: 'x' })
    promise.catch(() => {})
    await vi.advanceTimersByTimeAsync(3000)
    await expect(promise).rejects.toMatchObject({ message: 'Session expired', statusCode: 401 })
    expect(store.finished['modgen']?.state).toBe('failed')
    expect(store.finished['modgen']?.error?.message).toBe('Session expired')
    expect(store.active['modgen']).toBeUndefined()
  })

  it('settles an unknown job state as a failure', async () => {
    vi.useFakeTimers()
    vi.mocked(api.post).mockResolvedValue({
      data: { data: { jobId: 'abc123', state: 'queued' } },
    } as never)
    vi.mocked(api.get).mockResolvedValueOnce({
      data: {
        data: {
          jobId: 'abc123',
          job: {
            kind: 'module_generate',
            state: 'cancelled',
            attempt: 0,
            createdAt: new Date().toISOString(),
            budgetSeconds: 300,
          },
        },
      },
    } as never)

    const store = useGenerationJobsStore()
    const promise = store.run('modgen', '/api/v1/modgen/generate', { description: 'x' })
    promise.catch(() => {})
    await vi.advanceTimersByTimeAsync(3000)
    await expect(promise).rejects.toThrow('Unknown generation job state: cancelled')
    expect(store.finished['modgen']?.state).toBe('failed')
  })
})
