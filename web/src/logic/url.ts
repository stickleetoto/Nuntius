import { LONGEST, SHORTEST, type Range } from './range.ts'

// Everything a shared address restores. Only names listed here are written, so
// nothing else can end up in it.

export type View = 'devices' | 'device' | 'compare' | 'incidents'
export type Category = 'ok' | 'late' | 'missing' | 'unknown' | 'revoked'
export type Sort = 'attention' | 'silent' | 'name' | 'platform'

export interface Filter {
  /** null shows all groups, '' only devices without one. */
  group: string | null
  state: Category | null
  text: string
  sort: Sort
}

/** Missing parts match any series of the target. */
export interface SeriesRef {
  target: string
  family?: string
  metric?: string
  unit?: string
}

export interface State {
  view: View
  filter: Filter
  range: Range
  device: string | null
  other: string | null
  series: SeriesRef | null
}

export const START: State = {
  view: 'devices',
  filter: { group: null, state: null, text: '', sort: 'attention' },
  range: { kind: 'last', hours: 24 },
  device: null,
  other: null,
  series: null,
}

const VIEWS: View[] = ['devices', 'device', 'compare', 'incidents']
const CATEGORIES: Category[] = ['ok', 'late', 'missing', 'unknown', 'revoked']
const SORTS: Sort[] = ['attention', 'silent', 'name', 'platform']
const DEVICE_ID = /^node-[0-9a-f]{32}$/
const LONGEST_TEXT = 64

function pick<T extends string>(value: string | null, allowed: T[]): T | null {
  return allowed.find((a) => a === value) ?? null
}

function parseRange(p: URLSearchParams): Range {
  const from = Date.parse(p.get('from') ?? '')
  const to = Date.parse(p.get('to') ?? '')
  if (to - from >= SHORTEST && to - from <= LONGEST) return { kind: 'fixed', from, to }
  const hours = Number(p.get('hours'))
  if (Number.isInteger(hours) && hours >= 1 && hours <= 24 * 90) return { kind: 'last', hours }
  return START.range
}

/** Unusable parts fall back to their default instead of breaking the page. */
export function parse(search: string): State {
  const p = new URLSearchParams(search)
  const id = (name: string) => {
    const value = p.get(name)
    return value !== null && DEVICE_ID.test(value) ? value : null
  }
  const short = (name: string) => p.get(name)?.slice(0, LONGEST_TEXT)
  const target = short('target')
  const state: State = {
    view: pick(p.get('view'), VIEWS) ?? 'devices',
    filter: {
      group: short('group') ?? null,
      state: pick(p.get('state'), CATEGORIES),
      text: short('q') ?? '',
      sort: pick(p.get('sort'), SORTS) ?? 'attention',
    },
    range: parseRange(p),
    device: id('device'),
    other: id('with'),
    series: null,
  }
  if (target) {
    state.series = { target }
    for (const name of ['family', 'metric', 'unit'] as const) {
      const value = short(name)
      if (value !== undefined) state.series[name] = value
    }
  }
  if (state.view === 'device' && !state.device) state.view = 'devices'
  return state
}

export function format(s: State): string {
  const p = new URLSearchParams()
  if (s.view !== 'devices') p.set('view', s.view)
  if (s.device && (s.view === 'device' || s.view === 'compare')) p.set('device', s.device)
  if (s.other && s.view === 'compare') p.set('with', s.other)
  if (s.series && (s.view === 'device' || s.view === 'compare')) {
    for (const name of ['target', 'family', 'metric', 'unit'] as const) {
      const value = s.series[name]
      if (value !== undefined) p.set(name, value)
    }
  }
  if (s.filter.group !== null) p.set('group', s.filter.group)
  if (s.filter.state) p.set('state', s.filter.state)
  if (s.filter.text) p.set('q', s.filter.text)
  if (s.filter.sort !== 'attention') p.set('sort', s.filter.sort)
  if (s.range.kind === 'fixed') {
    p.set('from', new Date(s.range.from).toISOString().replace('.000', ''))
    p.set('to', new Date(s.range.to).toISOString().replace('.000', ''))
  } else if (s.range.hours !== 24) {
    p.set('hours', String(s.range.hours))
  }
  const text = p.toString()
  return text ? '?' + text : '/'
}
