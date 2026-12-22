import assert from 'node:assert/strict'
import test from 'node:test'
import { DAY, HOUR, MINUTE } from '../src/logic/range.ts'
import { Format, TEXTS, chooseLang, duration } from '../src/logic/text.ts'

test('both languages cover the same states and reasons', () => {
  for (const name of ['category', 'connection', 'kinds', 'presence', 'fields', 'reasons', 'incidentState'] as const) {
    assert.deepEqual(Object.keys(TEXTS.ko[name]).sort(), Object.keys(TEXTS.en[name]).sort())
  }
})

test('the browser language is used unless one was chosen', () => {
  assert.equal(chooseLang(null, ['ko-KR', 'en']), 'ko')
  assert.equal(chooseLang(null, ['de', 'ko']), 'ko')
  assert.equal(chooseLang(null, ['de']), 'en')
  assert.equal(chooseLang('en', ['ko']), 'en')
  assert.equal(chooseLang('x', ['ko']), 'ko')
})

test('durations use the two largest units', () => {
  const en = (ms: number) => duration(ms, TEXTS.en)
  assert.equal(en(-5), '0 s')
  assert.equal(en(59_400), '59 s')
  assert.equal(en(59 * MINUTE), '59 min')
  assert.equal(en(3 * HOUR), '3 h')
  assert.equal(en(27 * HOUR + 5 * MINUTE), '1 d 3 h')
  assert.equal(en(40 * DAY + HOUR), '40 d')
  assert.equal(duration(90 * MINUTE, TEXTS.ko), '1시간 30분')
})

test('small losses do not read as zero', () => {
  const f = new Format('en')
  assert.equal(f.percent(0), '0%')
  assert.equal(f.percent(0.001), '<0.01%')
  assert.equal(f.percent(12.345), '12.3%')
  assert.equal(f.number(12345.6), '12,346')
  assert.equal(f.age(-5 * MINUTE), 'in the future')
  assert.equal(f.age(-5000), '0 s ago')
})
