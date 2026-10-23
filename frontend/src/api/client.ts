import type {
  Feed,
  FeedCreatePayload,
  FeedSummary,
  FeedUpdatePayload,
  ItemsResponse,
  ListResponse,
} from '../types'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly fields: Record<string, string>

  constructor(status: number, code: string, message: string, fields: Record<string, string> = {}) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.fields = fields
  }
}

interface ErrorBody {
  error?: {
    code?: string
    message?: string
    fields?: Record<string, string>
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let response: Response
  try {
    response = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers:
        body === undefined
          ? { Accept: 'application/json' }
          : { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(20000),
    })
  } catch {
    throw new ApiError(0, 'network_error', 'Network request failed')
  }
  if (response.status === 204) return undefined as T
  let payload: unknown
  const text = await response.text()
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = undefined
    }
  }
  if (!response.ok) {
    const error = (payload as ErrorBody | undefined)?.error
    throw new ApiError(
      response.status,
      error?.code ?? 'http_error',
      error?.message ?? `HTTP ${response.status}`,
      error?.fields ?? {},
    )
  }
  return payload as T
}

function withCursor(path: string, cursor?: string | null, extra?: Record<string, string>): string {
  const params = new URLSearchParams(extra)
  if (cursor) params.set('cursor', cursor)
  const query = params.toString()
  return query ? `${path}?${query}` : path
}

export const api = {
  session: () => request<{ authenticated: boolean }>('GET', '/api/auth/session'),
  login: (password: string) => request<{ authenticated: boolean }>('POST', '/api/auth/login', { password }),
  logout: () => request<void>('POST', '/api/auth/logout'),

  listFeeds: (cursor?: string | null, limit = 50) =>
    request<ListResponse<FeedSummary>>('GET', withCursor('/api/feeds', cursor, { limit: String(limit) })),
  createFeed: (payload: FeedCreatePayload) => request<Feed>('POST', '/api/feeds', payload),
  updateFeed: (id: string, payload: FeedUpdatePayload) =>
    request<Feed>('PUT', `/api/feeds/${encodeURIComponent(id)}`, payload),
  deleteFeed: (id: string) => request<void>('DELETE', `/api/feeds/${encodeURIComponent(id)}`),
  getFeed: (id: string) => request<Feed>('GET', `/api/feeds/${encodeURIComponent(id)}`),
  refreshFeed: (id: string) =>
    request<{ job_id: string; status: string }>('POST', `/api/feeds/${encodeURIComponent(id)}/refresh`),
  resetToken: (id: string) =>
    request<{ output_url: string }>('POST', `/api/feeds/${encodeURIComponent(id)}/token/reset`),
  getItems: (id: string, cursor?: string | null, limit = 20) =>
    request<ItemsResponse>('GET', withCursor(`/api/feeds/${encodeURIComponent(id)}/items`, cursor, { limit: String(limit) })),
}
