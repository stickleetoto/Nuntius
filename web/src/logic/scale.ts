import { DAY, HOUR, MINUTE } from './range.ts'

/** Round axis labels from zero to at least max. */
export function valueTicks(max: number, about = 4): number[] {
  if (!(max > 0)) max = 1
  const rough = max / about
  const power = 10 ** Math.floor(Math.log10(rough))
  const step = [1, 2, 2.5, 5, 10].map((m) => m * power).find((s) => s >= rough * 0.999)!
  const count = Math.ceil(max / step - 1e-9)
  return Array.from({ length: count + 1 }, (_, i) => Number((i * step).toPrecision(12)))
}

const STEPS = [5 * MINUTE, 10 * MINUTE, 15 * MINUTE, 30 * MINUTE, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, DAY, 2 * DAY, 3 * DAY, 7 * DAY, 14 * DAY, 28 * DAY]

export interface TimeTicks {
  /** Labels name days instead of times. */
  days: boolean
  at: number[]
}

/** Ticks on round local times, at most `most` of them. */
export function timeTicks(from: number, to: number, most: number): TimeTicks {
  const step = STEPS.find((s) => (to - from) / s <= Math.max(most, 1)) ?? STEPS[STEPS.length - 1]!
  const start = new Date(from)
  const at: number[] = []
  for (let i = 0; ; i++) {
    // The Date constructor handles days with 23 or 25 hours.
    const t =
      step >= DAY
        ? new Date(start.getFullYear(), start.getMonth(), start.getDate() + (i * step) / DAY).getTime()
        : new Date(start.getFullYear(), start.getMonth(), start.getDate(), 0, (i * step) / MINUTE).getTime()
    if (t > to) break
    if (t >= from) at.push(t)
  }
  return { days: step >= DAY, at }
}
