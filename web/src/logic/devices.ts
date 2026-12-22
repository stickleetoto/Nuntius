import type { Connection, Device, Incident, Series } from './types.ts'
import type { Category, Filter, SeriesRef, Sort } from './url.ts'

const CATEGORY: Record<Connection, Category> = {
  fresh: 'ok',
  delayed: 'late',
  missing: 'missing',
  never_reported: 'unknown',
  uncertain: 'unknown',
  revoked: 'revoked',
}

/** A state this page does not know must never look healthy. */
export const categoryOf = (d: Device): Category => CATEGORY[d.connection] ?? 'unknown'

/** Since when nothing arrived. A device that never reported is silent since it was added. */
export const silentSince = (d: Device): number => Date.parse(d.last_received_at ?? d.registered_at)

export function filterDevices(all: Device[], f: Filter): Device[] {
  const text = f.text.trim().toLowerCase()
  return all.filter(
    (d) =>
      (f.group === null || (d.group ?? '') === f.group) &&
      (f.state === null || categoryOf(d) === f.state) &&
      (text === '' || d.alias.toLowerCase().includes(text)),
  )
}

const byName = (a: Device, b: Device) => a.alias.localeCompare(b.alias, undefined, { numeric: true })
const platform = (d: Device) => (d.os ? `${d.os}/${d.arch ?? ''}` : '\uffff')
const revokedLast = (a: Device, b: Device) => Number(a.connection === 'revoked') - Number(b.connection === 'revoked')

/** The hub already sends devices that need attention first. */
export function sortDevices(list: Device[], sort: Sort): Device[] {
  switch (sort) {
    case 'attention':
      return list
    case 'silent':
      // A revoked device cannot report, so its silence means nothing.
      return list.toSorted((a, b) => revokedLast(a, b) || silentSince(a) - silentSince(b) || byName(a, b))
    case 'name':
      return list.toSorted(byName)
    case 'platform':
      return list.toSorted((a, b) => platform(a).localeCompare(platform(b)) || byName(a, b))
  }
}

export type Counts = Record<Category, number>

export interface GroupCount {
  group: string
  total: number
  counts: Counts
}

/** Counts exactly the devices it is given, so sums always match the list. */
export function countGroups(shown: Device[]): GroupCount[] {
  const groups = new Map<string, GroupCount>()
  for (const d of shown) {
    const name = d.group ?? ''
    let g = groups.get(name)
    if (!g) groups.set(name, (g = { group: name, total: 0, counts: { ok: 0, late: 0, missing: 0, unknown: 0, revoked: 0 } }))
    g.total++
    g.counts[categoryOf(d)]++
  }
  // Devices without a group come last.
  return [...groups.values()].sort((a, b) => Number(a.group === '') - Number(b.group === '') || a.group.localeCompare(b.group))
}

export interface Affected {
  device: Device
  /** Set when reports are late, missing or carry an impossible time. */
  connection: 'delayed' | 'missing' | 'uncertain' | null
  incidents: Incident[]
  since: number
}

/** Devices with a problem now, the silent ones first and then the oldest problem. */
export function affected(shown: Device[], ongoing: Incident[]): Affected[] {
  const out: Affected[] = []
  for (const device of shown) {
    if (device.connection === 'revoked') continue
    const c = device.connection
    const connection = c === 'delayed' || c === 'missing' || c === 'uncertain' ? c : null
    const incidents = ongoing.filter((i) => i.device_id === device.device_id && i.state !== 'recovered')
    if (!connection && incidents.length === 0) continue
    const times = incidents.map((i) => Date.parse(i.opened_at))
    if (connection) times.push(silentSince(device))
    out.push({ device, connection, incidents, since: Math.min(...times) })
  }
  return out.sort((a, b) => Number(b.connection === 'missing') - Number(a.connection === 'missing') || a.since - b.since)
}

export const seriesKey = (s: Series): string => JSON.stringify([s.target, s.family, s.metric, s.unit])

export const refOf = (s: Series): SeriesRef => ({ target: s.target, family: s.family ?? '', metric: s.metric, unit: s.unit })

/** The series an address asks for, or null. Without a request the first one. */
export function pickSeries<S extends Series>(list: S[], ref: SeriesRef | null): S | null {
  if (!ref) return list[0] ?? null
  return (
    list.find(
      (s) =>
        s.target === ref.target &&
        (ref.family === undefined || (s.family ?? '') === ref.family) &&
        (ref.metric === undefined || s.metric === ref.metric) &&
        (ref.unit === undefined || s.unit === ref.unit),
    ) ?? null
  )
}
