import { pickSeries, refOf, seriesKey } from '../logic/devices.ts'
import type { Device, Series } from '../logic/types.ts'
import { useApp } from './context.ts'
import { SeriesSelect } from './DeviceView.tsx'
import { Charts, TimeBar, useIncidents, useSeries, useSpan, useTrack } from './Quality.tsx'

export function CompareView() {
  const { t, state, go, devices, hub } = useApp()
  const sorted = devices.toSorted((a, b) => a.alias.localeCompare(b.alias, undefined, { numeric: true }))
  const a = devices.find((d) => d.device_id === state.device)
  const b = devices.find((d) => d.device_id === state.other)
  const choose = (label: string, value: Device | undefined, set: (id: string | null) => void) => (
    <label className="grow">
      {label}
      <select value={value?.device_id ?? ''} onChange={(e) => set(e.target.value || null)}>
        <option value="">{t.choose}</option>
        {sorted.map((d) => <option key={d.device_id} value={d.device_id}>{d.alias}</option>)}
      </select>
    </label>
  )
  return (
    <>
      <h1>{t.compareTitle}</h1>
      <p className="quiet">{t.compareHelp}</p>
      <div className="filters">
        {choose(t.first, a, (device) => go({ ...state, device }))}
        {choose(t.second, b, (other) => go({ ...state, other }))}
      </div>
      {!hub.features.history ? <p>{t.noHistory}</p>
        : !a || !b || a === b ? <p>{t.chooseTwo}</p>
        : <Pair key={a.device_id + b.device_id} a={a} b={b} />}
    </>
  )
}

function Pair({ a, b }: { a: Device; b: Device }) {
  const { t, state, go } = useApp()
  const span = useSpan()
  const listA = useSeries(a.device_id, span)
  const listB = useSeries(b.device_id, span)
  const inA = listA.data?.series ?? []
  const inB = listB.data?.series ?? []
  const has = (list: Series[], s: Series) => list.some((o) => seriesKey(o) === seriesKey(s))
  // Shared targets first, so the default compares two real series.
  const all = [...inA.filter((s) => has(inB, s)), ...inA.filter((s) => !has(inB, s)), ...inB.filter((s) => !has(inA, s))]
  const series = pickSeries(all, state.series)
  const trackA = useTrack(a.device_id, series, span)
  const trackB = useTrack(b.device_id, series, span)
  const incidentsA = useIncidents(a.device_id, span)
  const incidentsB = useIncidents(b.device_id, span)
  if (listA.data === null || listB.data === null) return <p className="quiet">{listA.error || listB.error ? t.failed : t.loading}</p>
  const note = (s: Series) => (has(inA, s) && has(inB, s) ? '' : ` (${t.onlyOne(has(inA, s) ? a.alias : b.alias)})`)
  const of = (poll: typeof incidentsA, s: Series) => (poll.data?.incidents ?? []).filter((i) => i.target === s.target)
  return (
    <section>
      <TimeBar span={span} />
      {all.length === 0 ? <p className="quiet">{t.noSeries}</p> : (
        <div className="filters"><SeriesSelect all={all} value={series} onChange={(s) => go({ ...state, series: refOf(s) })} note={note} /></div>
      )}
      {series && (
        <Charts series={series} span={span} subjects={[
          { device: a, tone: 'a', loading: trackA, incidents: of(incidentsA, series) },
          { device: b, tone: 'b', loading: trackB, incidents: of(incidentsB, series) },
        ]} />
      )}
    </section>
  )
}
