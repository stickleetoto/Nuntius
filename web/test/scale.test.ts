import assert from 'node:assert/strict'
import test from 'node:test'
import { DAY, HOUR } from '../src/logic/range.ts'
import { timeTicks, valueTicks } from '../src/logic/scale.ts'

test('value axes start at zero and cover the highest value', () => {
  for (const max of [0.03, 0.9, 1, 7, 13.37, 99, 100, 101, 2500, 1e6]) {
    const ticks = valueTicks(max)
    assert.equal(ticks[0], 0)
    assert(ticks.at(-1)! >= max * 0.999, `${max}: ${ticks}`)
    assert(ticks.length >= 3 && ticks.length <= 6, `${max}: ${ticks}`)
  }
  assert.deepEqual(valueTicks(100), [0, 25, 50, 75, 100])
  assert.deepEqual(valueTicks(0.3), [0, 0.1, 0.2, 0.3])
  assert.deepEqual(valueTicks(0), valueTicks(1))
  assert.deepEqual(valueTicks(Number.NaN), valueTicks(1))
})

test('a week on a phone still has several labels', () => {
  const start = new Date(2026, 2, 20, 13).getTime()
  assert(timeTicks(start, start + 7 * DAY, 3).at.length >= 2)
})

test('time ticks are round, ordered, inside and few', () => {
  const start = new Date(2026, 2, 20, 13, 7).getTime()
  for (const length of [10 * 60_000, HOUR, 6 * HOUR, DAY, 7 * DAY, 30 * DAY, 92 * DAY]) {
    for (const most of [3, 6, 10]) {
      const ticks = timeTicks(start, start + length, most)
      assert(ticks.at.length <= most + 1, `${length} ${most}: ${ticks.at.length}`)
      assert(ticks.at.every((t, i) => t >= start && t <= start + length && (i === 0 || t > ticks.at[i - 1]!)))
      if (ticks.days) assert(ticks.at.every((t) => new Date(t).getHours() === 0))
      else assert(ticks.at.every((t) => new Date(t).getMinutes() % 5 === 0))
    }
  }
})
