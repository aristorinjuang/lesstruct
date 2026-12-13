export type GenerationJobKey = 'modgen' | 'themegen' | 'plugingen' | 'plugin-build'

export interface GenerationJobError {
  status: number
  code: string
  message: string
  details?: unknown
}

export interface GenerationJob {
  kind: string
  state: string
  stage?: string
  attempt: number
  createdAt: string
  startedAt?: string
  finishedAt?: string
  budgetSeconds: number
  result?: unknown
  error?: GenerationJobError
}

export interface GenerationQueue {
  running: number
  waiting: number
}

export interface GenerationJobRecord {
  key: GenerationJobKey
  jobId: string
  startPath: string
  statusPath: string
  job: GenerationJob | null
  queue: GenerationQueue | null
  failures: number
}

export interface GenerationNotice {
  key: GenerationJobKey
  job: GenerationJob
  resultName: string | null
  at: number
}
