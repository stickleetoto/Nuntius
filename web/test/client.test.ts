import assert from 'node:assert/strict'
import test from 'node:test'
import { ApiError, Client, isLost } from '../src/logic/client.ts'
import { reuse } from '../src/logic/reuse.ts'

const signal = new AbortController().signal

test('unchanged answers are reused without a body', async () => {
  const asked: (string | null)[] = []
  const client = new Client(async (_url, init) => {
    asked.push(new Headers(init?.headers).get('If-None-Match'))
    const headers = { ETag: '"a"', Date: 'Thu, 01 Jan 2026 00:00:00 GMT' }
    return asked.length === 1 ? new Response('{"n":1}', { headers }) : new Response(null, { status: 304, headers })
  })
  const first = await client.get('/x', signal)
  const second = await client.get('/x', signal)
  assert.deepEqual(asked, [null, '"a"'])
  assert.equal(first.data, second.data)
  assert.equal(second.hubTime, Date.UTC(2026, 0, 1))
})

test('a refusal is told apart from a lost hub', async () => {
  const answer = (status: number, body: string) => new Client(async () => new Response(body, { status })).get('/x', signal)
  await assert.rejects(() => answer(404, '{"code":"unknown_device","message":"no"}'), (e) => e instanceof ApiError && !isLost(e))
  await assert.rejects(() => answer(503, '{"code":"unavailable","message":"no"}'), isLost)
  await assert.rejects(() => answer(502, '<html>'), isLost)
  assert(isLost(new TypeError('failed to fetch')))
  assert(!isLost(null))
})

test('only changed items get a new identity', () => {
  const before = { devices: [{ device_id: 'a', n: 1, x: { y: [1] } }, { device_id: 'b', n: 1, x: { y: [1] } }] }
  assert.equal(reuse(before, structuredClone(before)), before)

  const after = structuredClone(before)
  after.devices[1]!.n = 2
  const merged = reuse(before, after)
  assert.notEqual(merged, before)
  assert.equal(merged.devices[0], before.devices[0])
  assert.notEqual(merged.devices[1], before.devices[1])
  assert.equal(merged.devices[1]!.x, before.devices[1]!.x)

  const reordered = reuse(before, { devices: structuredClone(before.devices).reverse() })
  assert.equal(reordered.devices[0], before.devices[1])
  assert.deepEqual(reuse(before, { devices: [] }), { devices: [] })
  assert.deepEqual(reuse({ a: 1, b: 2 }, { a: 1 }), { a: 1 })
  assert.deepEqual(reuse([{ hour: 'x' }], [{ hour: 'x' }, { hour: 'y' }]), [{ hour: 'x' }, { hour: 'y' }])
})
