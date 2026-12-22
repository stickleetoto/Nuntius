// The answers of /api/v1. See docs/protocol/web-api-v1.md. null means unknown.

export type Connection = 'fresh' | 'delayed' | 'missing' | 'never_reported' | 'uncertain' | 'revoked'

export interface Hub {
  api_version: number
  tool_version: string
  features: { history: boolean; incidents: boolean }
}

export interface Device {
  device_id: string
  alias: string
  group: string | null
  os: string | null
  arch: string | null
  registered_at: string
  connection: Connection
  last_received_at: string | null
  last_observed_at: string | null
  interval_seconds: number | null
  clock_offset_seconds: number | null
  clock_warning: boolean
  reports: number
  certificate_not_after: string | null
}

export type Presence = 'present' | 'absent' | 'unknown'

export interface Route {
  default: Presence
  link: string | null
}

export interface Report {
  received_at: string
  observed_at: string
  tool_version: string
  links: { ref: string; kind: string; up: boolean; mtu: number | null }[]
  routes: { ipv4: Route; ipv6: Route }
  dns: { status: string; server_count: number | null }
  missing: { field: string; reason: string }[]
}

export interface Series {
  target: string
  family: string | null
  metric: string
  unit: string
}

interface Counts {
  attempts: number
  successes: number
  min: number | null
  median: number | null
  max: number | null
  failures: Record<string, number>
}

export interface HourlyPoint extends Counts {
  hour: string
  measurements: number
  mean: number | null
  p95: number | null
  missing_seconds: number
}

export interface RawPoint extends Counts {
  at: string
  interval_seconds: number | null
}

export interface Incident {
  incident_id: string
  device_id: string
  target: string
  rule: string
  state: 'open' | 'acknowledged' | 'recovered'
  opened_at: string
  last_seen_at: string
  recovered_at: string | null
  no_data: boolean
}
