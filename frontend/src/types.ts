export type SourceStatus = 'pending' | 'ok' | 'error'
export type JobStatus = 'queued' | 'running' | 'succeeded' | 'partial' | 'failed' | 'interrupted'

export interface Source {
  id: string
  url: string
  position: number
  title: string
  status: SourceStatus
  last_attempt_at: string | null
  last_success_at: string | null
  last_error_code?: string
}

export interface JobSource {
  source_id: string
  status: string
  http_status: number | null
  error_code?: string
  item_count: number
  started_at: string | null
  finished_at: string | null
}

export interface Job {
  id: string
  feed_id: string
  config_version: number
  status: JobStatus
  trigger_kind: string
  requested_at: string
  started_at: string | null
  finished_at: string | null
  source_total: number
  source_succeeded: number
  source_failed: number
  last_error_code?: string
  sources?: JobSource[]
}

export interface FeedSummary {
  id: string
  title: string
  description: string
  interval_minutes: number
  max_items: number
  config_version: number
  created_at: string
  updated_at: string
  next_fetch_at: string
  last_published_at: string | null
  output_url: string
  snapshot_ready: boolean
  snapshot_generation: number
  item_count: number
  published_config_version: number
  last_job_status?: JobStatus
}

export interface Feed extends FeedSummary {
  active_job: Job | null
  sources: Source[]
}

export interface Enclosure {
  url: string
  type: string
  length: number
}

export interface Item {
  id: string
  title: string
  link: string
  summary_html: string
  published_at: string
  source_title: string
  source_url: string
  enclosure: Enclosure | null
  podcast_metadata: Record<string, string>
}

export interface ListResponse<T> {
  items: T[]
  next_cursor: string | null
}

export interface ItemsResponse {
  items: Item[]
  next_cursor: string | null
  snapshot_ready: boolean
  generation: number
}

export interface FeedFormState {
  title: string
  description: string
  interval_minutes: number
  max_items: number
  sources: Array<{ id?: string; url: string; key?: string }>
}

export interface FeedCreatePayload {
  title: string
  description: string
  interval_minutes: number
  max_items: number
  sources: Array<{ id?: string; url: string; key?: string }>
}

export interface FeedUpdatePayload extends FeedCreatePayload {
  config_version: number
}
