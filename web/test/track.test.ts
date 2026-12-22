import assert from 'node:assert/strict'
import test from 'node:test'
import { HOUR, MINUTE } from '../src/logic/range.ts'
import { fromHourly, fromRaw, nearest, runs, totals } from '../src/logic/track.ts'
import type { HourlyPoint, RawPoint } from '../src/logic/types.ts'

const T = Date.parse('2026-01-02T00:00:00Z')

const hour = (n: number, change: Partial<HourlyPoint> = {}): HourlyPoint => ({
  hour: new Date(T + n * HOUR).toISOString(), measurements: 12, attempts: 48, successes: 48,
  min: 1, mean: 2, median: 2, p95: 3, max: 4, failures: {}, missing_seconds: 0, ...change,
})

const raw = (minute: number, change: Partial<RawPoint> = {}): RawPoint => ({
  at: new Date(T + minute * MINUTE).toISOString(), interval_seconds: 300, attempts: 4, successes: 4, min: 1, median: 2, max: 3, failures: {}, ...change,
})

const lengths = (points: Parameters<typeof runs>[0]) => runs(points, (p) => p.mid).map((r) => r.length)

test('an hour without measurements splits the line', () => {
  const track = fromHourly([hour(0), hour(1), hour(3), hour(4)], T, T + 5 * HOUR, T + 100 * HOUR)
  assert.deepEqual(lengths(track.points), [2, 2])
  assert.deepEqual(track.gaps, [{ from: T + 2 * HOUR, to: T + 3 * HOUR, partial: false }])
})

test('an incomplete hour is not joined to its neighbours', () => {
  const track = fromHourly([hour(0), hour(1, { missing_seconds: 1800 }), hour(2), hour(3, { missing_seconds: 300 })], T, T + 4 * HOUR, T + 100 * HOUR)
  assert.deepEqual(lengths(track.points), [1, 1, 2])
  assert.deepEqual(track.gaps, [{ from: T + HOUR, to: T + 2 * HOUR, partial: true }])
})

test('the rest of the current hour is not missing', () => {
  const now = T + HOUR + 10 * MINUTE
  const track = fromHourly([hour(0), hour(1, { missing_seconds: 2700 })], T, T + 2 * HOUR, now)
  assert.deepEqual(lengths(track.points), [2])
  assert.deepEqual(track.gaps, [])
})

test('missing time at both ends is marked, the future is not', () => {
  const track = fromHourly([hour(2)], T, T + 9 * HOUR, T + 6 * HOUR + 5 * MINUTE)
  assert.deepEqual(track.gaps, [{ from: T, to: T + 2 * HOUR, partial: false }, { from: T + 3 * HOUR, to: T + 6 * HOUR, partial: false }])
  assert.deepEqual(fromHourly([], T, T + 9 * HOUR, T + 6 * HOUR).gaps, [{ from: T, to: T + 6 * HOUR, partial: false }])
})

test('single measurements split where one was skipped', () => {
  const track = fromRaw([raw(0), raw(5), raw(11), raw(25), raw(30)], T, T + 31 * MINUTE, T + HOUR)
  assert.deepEqual(lengths(track.points), [3, 2])
  assert.deepEqual(track.gaps, [{ from: T + 16 * MINUTE, to: T + 25 * MINUTE, partial: false }])
})

test('a silent end is a gap', () => {
  const track = fromRaw([raw(0), raw(5)], T, T + 2 * HOUR, T + HOUR)
  assert.deepEqual(track.gaps, [{ from: T + 10 * MINUTE, to: T + HOUR, partial: false }])
  assert.deepEqual(fromRaw([], T, T + 2 * HOUR, T + HOUR).gaps, [{ from: T, to: T + HOUR, partial: false }])
})

test('without an interval points stay separate and no gap is claimed', () => {
  const track = fromRaw([raw(0, { interval_seconds: null }), raw(5, { interval_seconds: null })], T, T + HOUR, T + HOUR)
  assert.deepEqual(lengths(track.points), [1, 1])
  assert.deepEqual(track.gaps, [])
})

test('failed attempts are loss, not a latency of zero', () => {
  const failed = raw(5, { successes: 0, median: null, min: null, max: null, failures: { timeout: 4 } })
  const track = fromRaw([raw(0), failed, raw(10, { successes: 3 }), raw(15)], T, T + 16 * MINUTE, T + HOUR)
  assert.deepEqual(lengths(track.points), [1, 2])
  assert.equal(track.points[1]!.mid, null)
  assert.deepEqual(track.points.map((p) => p.loss), [0, 100, 25, 0])
  assert.deepEqual(totals(track), { attempts: 16, failed: 5 })
  assert.equal(runs(track.points, (p) => p.loss).length, 1)
})

test('nothing is read out inside a gap', () => {
  const track = fromHourly([hour(0), hour(3)], T, T + 4 * HOUR, T + 100 * HOUR)
  assert.equal(nearest(track, T + 2 * HOUR), null)
  assert.equal(nearest(track, T + 10 * MINUTE)?.label, T)
  assert.equal(nearest({ points: [], gaps: [] }, T), null)
})
