import assert from 'node:assert/strict'
import test from 'node:test'
import { affected, categoryOf, countGroups, filterDevices, pickSeries, sortDevices } from '../src/logic/devices.ts'
import type { Connection, Device, Incident } from '../src/logic/types.ts'
import { START, type Category, type Filter } from '../src/logic/url.ts'

const id = (n: number) => `node-${n.toString(16).padStart(32, '0')}`

const device = (n: number, connection: Connection, group: string | null, last: string | null): Device => ({
  device_id: id(n), alias: `pi-${n}`, group, os: n % 2 ? 'linux' : null, arch: 'arm64', registered_at: '2026-01-05T00:00:00Z', connection,
  last_received_at: last, last_observed_at: last, interval_seconds: 300, clock_offset_seconds: 0, clock_warning: false, reports: 1, certificate_not_after: null,
})

const all = [
  device(1, 'missing', 'home', '2026-01-08T00:00:00Z'),
  device(2, 'missing', 'lab', '2026-01-03T00:00:00Z'),
  device(3, 'uncertain', 'home', '2026-01-10T00:00:00Z'),
  device(4, 'delayed', null, '2026-01-09T00:00:00Z'),
  device(5, 'never_reported', 'lab', null),
  device(6, 'fresh', 'home', '2026-01-10T00:00:00Z'),
  device(10, 'fresh', 'home', '2026-01-10T00:00:00Z'),
  device(7, 'revoked', 'home', '2025-01-01T00:00:00Z'),
]
const filter = (change: Partial<Filter>): Filter => ({ ...START.filter, ...change })

test('counts always equal the filtered list', () => {
  for (const group of [null, '', 'home', 'lab', 'gone']) {
    for (const state of [null, 'ok', 'late', 'missing', 'unknown', 'revoked'] as (Category | null)[]) {
      for (const text of ['', 'pi-1', 'x']) {
        const shown = filterDevices(all, filter({ group, state, text }))
        const groups = countGroups(shown)
        assert.equal(groups.reduce((n, g) => n + g.total, 0), shown.length)
        for (const g of groups) {
          assert.equal(Object.values(g.counts).reduce((a, b) => a + b, 0), g.total)
          for (const [name, n] of Object.entries(g.counts)) {
            assert.equal(n, shown.filter((d) => (d.group ?? '') === g.group && categoryOf(d) === name).length)
          }
        }
      }
    }
  }
})

test('the longest silent device comes first, revoked ones last', () => {
  assert.deepEqual(sortDevices(all, 'silent').map((d) => d.alias), ['pi-2', 'pi-5', 'pi-1', 'pi-4', 'pi-3', 'pi-6', 'pi-10', 'pi-7'])
})

test('sorting keeps every device', () => {
  assert.deepEqual(sortDevices(all, 'name').map((d) => d.alias), ['pi-1', 'pi-2', 'pi-3', 'pi-4', 'pi-5', 'pi-6', 'pi-7', 'pi-10'])
  assert.equal(sortDevices(all, 'platform').length, all.length)
  assert.equal(sortDevices(all, 'platform').at(-1)!.os, null)
})

test('an unknown state is not healthy', () => {
  assert.equal(categoryOf(device(1, 'something_new' as Connection, null, null)), 'unknown')
})

test('affected devices name each problem once', () => {
  const incident = (n: number, state: Incident['state'], opened: string): Incident => ({
    incident_id: `i${n}`, device_id: id(n), target: 'web', rule: 'slow', state, opened_at: opened, last_seen_at: opened, recovered_at: null, no_data: false,
  })
  const list = affected(all, [incident(6, 'open', '2026-01-02T00:00:00Z'), incident(10, 'recovered', '2026-01-02T00:00:00Z'), incident(1, 'acknowledged', '2026-01-07T00:00:00Z')])
  assert.deepEqual(list.map((a) => a.device.alias), ['pi-2', 'pi-1', 'pi-6', 'pi-4', 'pi-3'])
  assert.equal(list[1]!.since, Date.parse('2026-01-07T00:00:00Z'))
  assert.equal(list[2]!.connection, null)
})

test('a series is found by the parts that are given', () => {
  const list = [
    { target: 'web', family: 'ipv4', metric: 'rtt', unit: 'ms' },
    { target: 'web', family: null, metric: 'rtt', unit: 'ms' },
  ]
  assert.equal(pickSeries(list, null), list[0])
  assert.equal(pickSeries(list, { target: 'web' }), list[0])
  assert.equal(pickSeries(list, { target: 'web', family: '' }), list[1])
  assert.equal(pickSeries(list, { target: 'web', family: 'ipv6' }), null)
  assert.equal(pickSeries([], null), null)
})
