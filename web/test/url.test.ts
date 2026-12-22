import assert from 'node:assert/strict'
import test from 'node:test'
import { DAY, HOUR, LONGEST, MINUTE, fixed, resolve, shift, wholeHours, zoom } from '../src/logic/range.ts'
import { START, format, parse, type State } from '../src/logic/url.ts'

const A = 'node-' + 'a'.repeat(32)
const B = 'node-' + 'b'.repeat(32)
const NOW = Date.parse('2026-03-01T12:02:03Z')

test('an address restores the view', () => {
  const states: State[] = [
    START,
    { ...START, filter: { group: 'home & lab', state: 'missing', text: '부엌 100%', sort: 'silent' } },
    { ...START, filter: { ...START.filter, group: '' }, range: { kind: 'last', hours: 720 } },
    { ...START, view: 'incidents' },
    { ...START, view: 'device', device: A, series: { target: 'web', family: '', metric: 'rtt', unit: 'ms' }, range: { kind: 'fixed', from: NOW - DAY, to: NOW } },
    { ...START, view: 'compare', device: A, other: B, series: { target: 'web' } },
  ]
  for (const s of states) assert.deepEqual(parse(format(s)), s)
})

test('an address holds only known fields', () => {
  assert.equal(format(parse('?token=secret&q=pi&password=x')), '?q=pi')
  const names = new Set(['view', 'device', 'with', 'target', 'family', 'metric', 'unit', 'group', 'state', 'q', 'sort', 'from', 'to', 'hours'])
  const full = format({ view: 'compare', device: A, other: B, series: { target: 't', family: 'f', metric: 'm', unit: 'u' }, filter: { group: 'g', state: 'ok', text: 'q', sort: 'name' }, range: { kind: 'last', hours: 48 } })
  for (const name of new URLSearchParams(full).keys()) assert(names.has(name), name)
})

test('unusable parts fall back', () => {
  const s = parse('?view=admin&state=great&sort=x&hours=-1&from=2026-01-02T00:00:00Z&to=2026-01-01T00:00:00Z&device=../../x')
  assert.deepEqual(s, START)
  assert.equal(parse('?view=device').view, 'devices')
  assert.deepEqual(parse('?from=2020-01-01T00:00:00Z&to=2026-01-01T00:00:00Z').range, START.range)
})

test('live ranges ask the same question until the next step', () => {
  const span = resolve({ kind: 'last', hours: 24 }, NOW)
  assert.deepEqual(span, resolve({ kind: 'last', hours: 24 }, NOW + 2 * MINUTE))
  assert.equal(span.to, Date.parse('2026-03-01T12:05:00Z'))
  assert.equal(span.raw, true)
  assert.equal(resolve({ kind: 'last', hours: 168 }, NOW).raw, false)
})

test('zoom keeps the middle, the limits and the past', () => {
  const span = { from: NOW - 10 * DAY, to: NOW - 8 * DAY, raw: true }
  const closer = resolve(zoom(span, 0.5, NOW), NOW)
  assert.equal(closer.to - closer.from, DAY)
  assert(Math.abs((closer.to + closer.from) / 2 - (NOW - 9 * DAY)) < MINUTE)
  const widest = resolve(zoom(span, 1000, NOW), NOW)
  assert.equal(widest.to - widest.from, LONGEST)
  assert(widest.to <= NOW + MINUTE)
  const narrowest = resolve(fixed(NOW - 1000, NOW, NOW), NOW)
  assert.equal(narrowest.to - narrowest.from, 10 * MINUTE)
  assert.equal(resolve(shift(span, -0.5, NOW), NOW).to, Math.round((span.to - DAY) / MINUTE) * MINUTE)
  assert.equal(resolve(shift(span, 100, NOW), NOW).to, Date.parse('2026-03-01T12:03:00Z'))
})

test('hourly requests include the first and last hour', () => {
  const span = { from: Date.parse('2026-01-01T10:20:00Z'), to: Date.parse('2026-01-01T12:40:00Z'), raw: false }
  const hours = wholeHours(span)
  assert.equal(hours.to - hours.from, 3 * HOUR)
  assert.equal(hours.from, Date.parse('2026-01-01T10:00:00Z'))
})
