export class ApiError extends Error {
  readonly status: number
  readonly code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export interface Answer<T> {
  data: T
  /** The clock of the hub. The browser may run on another machine with another time. */
  hubTime: number | null
}

const KEPT_ANSWERS = 40

/** Reads the API and asks only for changes. Answers stay in memory, never on disk. */
export class Client {
  private kept = new Map<string, { tag: string; data: unknown }>()
  private fetch: typeof fetch

  constructor(fetcher: typeof fetch = (...args) => fetch(...args)) {
    this.fetch = fetcher
  }

  async get<T>(path: string, signal: AbortSignal): Promise<Answer<T>> {
    const known = this.kept.get(path)
    const response = await this.fetch(path, {
      signal,
      cache: 'no-store',
      credentials: 'same-origin',
      redirect: 'error',
      headers: known ? { 'If-None-Match': known.tag } : {},
    })
    const date = Date.parse(response.headers.get('Date') ?? '')
    const hubTime = Number.isNaN(date) ? null : date
    if (response.status === 304 && known) return { data: known.data as T, hubTime }
    if (!response.ok) {
      const body = (await response.json().catch(() => ({}))) as { code?: string; message?: string }
      throw new ApiError(response.status, body.code ?? 'unknown', body.message ?? `HTTP ${response.status}`)
    }
    const data = (await response.json()) as T
    const tag = response.headers.get('ETag')
    this.kept.delete(path)
    if (tag) this.kept.set(path, { tag, data })
    if (this.kept.size > KEPT_ANSWERS) this.kept.delete(this.kept.keys().next().value!)
    return { data, hubTime }
  }
}

/** A refusal is an answer. Everything else means the hub cannot be used now. */
export const isLost = (error: unknown): boolean =>
  error !== null && (!(error instanceof ApiError) || error.code === 'unavailable' || error.code === 'unknown')

export function query(params: Record<string, string>): string {
  return '?' + new URLSearchParams(params).toString()
}

export const iso = (t: number): string => new Date(t).toISOString().replace('.000Z', 'Z')
