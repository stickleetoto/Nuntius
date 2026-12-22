export const MINUTE = 60_000
export const HOUR = 60 * MINUTE
export const DAY = 24 * HOUR

/** "last" follows the clock of the hub; "fixed" stays where it is. */
export type Range = { kind: 'last'; hours: number } | { kind: 'fixed'; from: number; to: number }

export const PRESETS = [24, 24 * 7, 24 * 30, 24 * 90]
export const SHORTEST = 10 * MINUTE
export const LONGEST = 92 * DAY

/** Up to this length every single measurement is drawn, above it one point per hour. */
const RAW_UP_TO = 48 * HOUR

export interface Span {
  from: number
  to: number
  raw: boolean
}

/** Live ranges end on a round time, so repeated requests stay the same. */
export function resolve(range: Range, now: number): Span {
  if (range.kind === 'fixed') return { from: range.from, to: range.to, raw: range.to - range.from <= RAW_UP_TO }
  const length = range.hours * HOUR
  const raw = length <= RAW_UP_TO
  const step = raw ? 5 * MINUTE : HOUR
  const to = Math.ceil(now / step) * step
  return { from: to - length, to, raw }
}

/** Keeps a range within the limits and not entirely in the future. */
export function fixed(from: number, to: number, now: number): Range {
  const length = Math.min(Math.max(to - from, SHORTEST), LONGEST)
  const middle = (from + to) / 2
  const end = Math.min(middle + length / 2, Math.ceil(now / MINUTE) * MINUTE)
  const toMinute = Math.round(end / MINUTE) * MINUTE
  return { kind: 'fixed', from: toMinute - Math.round(length / MINUTE) * MINUTE, to: toMinute }
}

/** factor 0.5 shows half of the time around the middle, 2 twice as much. */
export function zoom(span: Span, factor: number, now: number, middle = (span.from + span.to) / 2): Range {
  const half = ((span.to - span.from) * factor) / 2
  return fixed(middle - half, middle + half, now)
}

export function shift(span: Span, part: number, now: number): Range {
  const by = (span.to - span.from) * part
  return fixed(span.from + by, span.to + by, now)
}

/** The hours that touch a span. The hub selects hours by their start. */
export function wholeHours(span: Span): { from: number; to: number } {
  return { from: Math.floor(span.from / HOUR) * HOUR, to: Math.ceil(span.to / HOUR) * HOUR }
}
