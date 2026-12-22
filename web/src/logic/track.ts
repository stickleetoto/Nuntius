import { HOUR } from './range.ts'
import type { HourlyPoint, RawPoint } from './types.ts'

/** One drawn position. Values are null when every attempt failed. */
export interface Point {
  /** Where it is drawn: the time of a measurement or the middle of an hour. */
  t: number
  /** What the time label says. */
  label: number
  mid: number | null
  low: number | null
  high: number | null
  /** Share of failed attempts in percent. */
  loss: number
  attempts: number
  failed: number
  failures: Record<string, number>
  /** Whether nothing is missing between the previous point and this one. */
  linked: boolean
  missingSeconds: number
}

/** Time without measurements. partial means somewhere within this hour. */
export interface Gap {
  from: number
  to: number
  partial: boolean
}

export interface Track {
  points: Point[]
  gaps: Gap[]
}

/** Shorter holes are normal jitter of a schedule. */
const TOLERATED_SECONDS = 600

function common(p: HourlyPoint | RawPoint) {
  const failed = p.attempts - p.successes
  return { mid: p.median, low: p.min, attempts: p.attempts, failed, loss: p.attempts > 0 ? (100 * failed) / p.attempts : 0, failures: p.failures }
}

/** Hours without any measurement are absent from the answer. */
export function fromHourly(hours: HourlyPoint[], from: number, to: number, now: number): Track {
  const out: Track = { points: [], gaps: [] }
  let covered = Math.floor(from / HOUR) * HOUR
  let previousComplete = false
  for (const h of hours) {
    const start = Date.parse(h.hour)
    const end = start + HOUR
    // The rest of the current hour is not missing, it has not happened yet.
    const ahead = Math.max(0, Math.min(HOUR, end - now)) / 1000
    const missingSeconds = Math.max(0, Math.round(h.missing_seconds - ahead))
    const complete = missingSeconds <= TOLERATED_SECONDS
    if (start > covered) out.gaps.push({ from: covered, to: start, partial: false })
    if (!complete) out.gaps.push({ from: start, to: end, partial: true })
    out.points.push({
      ...common(h),
      high: h.p95 ?? h.max,
      t: start + HOUR / 2,
      label: start,
      linked: start === covered && previousComplete && complete,
      missingSeconds,
    })
    covered = end
    previousComplete = complete
  }
  const until = Math.min(to, Math.floor(now / HOUR) * HOUR)
  if (until > covered) out.gaps.push({ from: covered, to: until, partial: false })
  return out
}

export function fromRaw(raw: RawPoint[], from: number, to: number, now: number): Track {
  const out: Track = { points: [], gaps: [] }
  const until = Math.min(to, now)
  let previous: { t: number; interval: number | null } | null = null
  for (const m of raw) {
    const t = Date.parse(m.at)
    const interval = m.interval_seconds === null ? null : m.interval_seconds * 1000
    let linked = false
    if (previous === null) {
      if (interval !== null && t - from > 1.5 * interval) out.gaps.push({ from, to: t, partial: false })
    } else if (previous.interval !== null) {
      // Without an announced interval nobody can tell a gap from a long pause,
      // so such points are never connected.
      linked = t - previous.t <= 1.5 * previous.interval
      if (!linked) out.gaps.push({ from: previous.t + previous.interval, to: t, partial: false })
    }
    out.points.push({ ...common(m), high: m.max, t, label: t, linked, missingSeconds: 0 })
    previous = { t, interval }
  }
  if (previous === null) {
    if (until > from) out.gaps.push({ from, to: until, partial: false })
  } else if (previous.interval !== null && until - previous.t > 1.5 * previous.interval) {
    out.gaps.push({ from: previous.t + previous.interval, to: until, partial: false })
  }
  return out
}

/** Runs of points that may be joined by a line. A run of one is drawn as a dot. */
export function runs(points: Point[], value: (p: Point) => number | null): Point[][] {
  const out: Point[][] = []
  let open = false
  for (const p of points) {
    if (value(p) === null) {
      open = false
      continue
    }
    if (open && p.linked) out[out.length - 1]!.push(p)
    else out.push([p])
    open = true
  }
  return out
}

/** The point closest to a time, or null when it lies in a gap. */
export function nearest(track: Track, t: number): Point | null {
  if (track.gaps.some((g) => !g.partial && t > g.from && t < g.to)) return null
  let best: Point | null = null
  for (const p of track.points) {
    if (best === null || Math.abs(p.t - t) < Math.abs(best.t - t)) best = p
  }
  return best
}

export function totals(track: Track): { attempts: number; failed: number } {
  let attempts = 0
  let failed = 0
  for (const p of track.points) {
    attempts += p.attempts
    failed += p.failed
  }
  return { attempts, failed }
}
