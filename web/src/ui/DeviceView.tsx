import { categoryOf, pickSeries, refOf, seriesKey, silentSince } from '../logic/devices.ts'
import type { Device, Report, Route, Series } from '../logic/types.ts'
import { useApp } from './context.ts'
import { usePoll } from './hooks.ts'
import { IncidentTable } from './IncidentsView.tsx'
import { DeviceState, Known, Link, Time } from './parts.tsx'
import { Charts, TimeBar, seriesName, useIncidents, useSeries, useSpan, useTrack } from './Quality.tsx'

export function DeviceView() {
  const { t, f, now, state, devices, hub } = useApp()
  const device = devices.find((d) => d.device_id === state.device)
  const back = <p><Link to={{ ...state, view: 'devices', device: null, series: null }}>← {t.back}</Link></p>
  if (!device) return <>{back}<p>{t.notEnrolled}</p></>
  const last = silentSince(device)
  const age = f.duration(now - last)
  return (
    <>
      {back}
      <h1>{device.alias}</h1>
      <p className="lead">
        <DeviceState device={device} />{' '}
        {device.connection === 'missing' && t.noReportSince(f.dateTime(last), age)}
        {device.connection === 'delayed' && t.lateSince(f.dateTime(last), age)}
        {device.connection === 'uncertain' && t.uncertainSince}
      </p>
      <Facts device={device} />
      {hub.features.history ? <Quality key={device.device_id} device={device} /> : <section><h2>{t.quality}</h2><p className="quiet">{t.noHistory}</p></section>}
      <Latest key={`report ${device.device_id}`} device={device} />
    </>
  )
}

function Facts({ device: d }: { device: Device }) {
  const { t, f, now } = useApp()
  const expired = d.certificate_not_after !== null && Date.parse(d.certificate_not_after) < now
  return (
    <dl className="facts">
      <div><dt>{t.group}</dt><dd>{d.group ?? t.noGroup}</dd></div>
      <div><dt>{t.platform}</dt><dd><Known value={d.os && `${d.os}/${d.arch ?? '?'}`} /></dd></div>
      <div><dt>{t.lastReport}</dt><dd>{d.last_received_at ? <><Time at={Date.parse(d.last_received_at)} /> ({f.age(now - Date.parse(d.last_received_at))})</> : t.never}</dd></div>
      <div><dt>{t.interval}</dt><dd><Known value={d.interval_seconds && f.duration(d.interval_seconds * 1000)} /></dd></div>
      <div><dt>{t.clockOffset}</dt><dd><Known value={d.clock_offset_seconds === null ? null : f.duration(Math.abs(d.clock_offset_seconds) * 1000)} /></dd></div>
      <div><dt>{t.reports}</dt><dd>{d.reports}</dd></div>
      <div>
        <dt>{t.certificate}</dt>
        <dd><Known value={d.certificate_not_after && <><Time at={Date.parse(d.certificate_not_after)} />{expired && d.connection !== 'revoked' && <strong> {t.certificateExpired}</strong>}</>} /></dd>
      </div>
    </dl>
  )
}

function Quality({ device }: { device: Device }) {
  const { t, state, go } = useApp()
  const span = useSpan()
  const list = useSeries(device.device_id, span)
  const all = list.data?.series ?? []
  const series = pickSeries(all, state.series)
  const loading = useTrack(device.device_id, series, span)
  const here = useIncidents(device.device_id, span)
  const active = here.data?.incidents ?? []
  return (
    <section aria-labelledby="quality">
      <h2 id="quality">{t.quality}</h2>
      <TimeBar span={span} />
      {list.data === null ? <p className="quiet">{list.error ? t.failed : t.loading}</p> : all.length === 0 ? <p className="quiet">{t.noSeries}</p> : (
        <>
          <div className="filters">
            <SeriesSelect all={all} value={series} onChange={(s) => go({ ...state, series: refOf(s) })} />
            <Link className="button" to={{ ...state, view: 'compare', other: null, series: series && refOf(series) }}>{t.compareWith}</Link>
          </div>
          {series && <Charts subjects={[{ device, tone: 'a', loading, incidents: active.filter((i) => i.target === series.target) }]} series={series} span={span} />}
        </>
      )}
      {active.length > 0 && <><h3>{t.incidentsHere}</h3><IncidentTable list={active} here /></>}
      {here.error !== null && <p className="notice">{t.failed} ({t.incidentsHere})</p>}
    </section>
  )
}

export function SeriesSelect({ all, value, onChange, note }: { all: Series[]; value: Series | null; onChange: (s: Series) => void; note?: (s: Series) => string }) {
  const { t } = useApp()
  return (
    <label className="grow">
      {t.target}
      <select value={value ? seriesKey(value) : ''} onChange={(e) => { const s = all.find((o) => seriesKey(o) === e.target.value); if (s) onChange(s) }}>
        {!value && <option value="">–</option>}
        {all.map((s) => <option key={seriesKey(s)} value={seriesKey(s)}>{seriesName(s, all)}{note?.(s)}</option>)}
      </select>
    </label>
  )
}

function Latest({ device }: { device: Device }) {
  const { t, f, client, refresh } = useApp()
  const path = `/api/v1/devices/${device.device_id}`
  const poll = usePoll<{ report: Report | null }>(path, (signal) => client.get(path, signal), refresh)
  if (poll.data === null) return <section><h2>{t.latest}</h2><p className="quiet">{poll.error ? t.failed : t.loading}</p></section>
  const r = poll.data.report
  if (!r) return <section><h2>{t.latest}</h2><p className="quiet">{t.nothingReported}</p></section>
  const routed = (ref: string) => [r.routes.ipv4.link === ref && 'IPv4', r.routes.ipv6.link === ref && 'IPv6'].filter(Boolean).join(', ')
  const route = (v: Route) =>
    v.default === 'unknown' ? null : v.default === 'absent' ? t.none : `${t.presence.present}, ${v.link ? t.via(v.link) : t.viaUnknown}`
  return (
    <section aria-labelledby="latest">
      <h2 id="latest">{t.latest}</h2>
      <p className="quiet">{categoryOf(device) === 'ok' ? <>{t.observedAt}: <Time at={Date.parse(r.observed_at)} /></> : t.latestOld(f.dateTime(Date.parse(r.received_at)))}</p>
      <div className="columns">
        <div>
          <h3>{t.links}</h3>
          <table className="links">
            <thead><tr><th scope="col">{t.link}</th><th scope="col">{t.state}</th><th scope="col">{t.mtu}</th><th scope="col">{t.defaultRoute}</th></tr></thead>
            <tbody>
              {r.links.map((l) => (
                <tr key={l.ref}>
                  <th scope="row">{l.ref}<small>{t.kinds[l.kind] ?? l.kind}</small></th>
                  <td>{l.up ? t.up : t.down}</td>
                  <td><Known value={l.mtu} /></td>
                  <td>{routed(l.ref)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div>
          <h3>{t.routes}</h3>
          <dl className="pairs">
            <div><dt>{t.ipv4Route}</dt><dd><Known value={route(r.routes.ipv4)} /></dd></div>
            <div><dt>{t.ipv6Route}</dt><dd><Known value={route(r.routes.ipv6)} /></dd></div>
            <div><dt>{t.dnsServers}</dt><dd><Known value={r.dns.server_count} /></dd></div>
            <div><dt>{t.toolVersion}</dt><dd><Known value={r.tool_version || null} /></dd></div>
          </dl>
          <h3>{t.warnings}</h3>
          {r.missing.length === 0 ? <p className="quiet">{t.noWarnings}</p> : (
            <ul>{r.missing.map((m) => <li key={m.field}><strong>{t.fields[m.field] ?? m.field}</strong> {t.reasons[m.reason] ?? m.reason}</li>)}</ul>
          )}
        </div>
      </div>
    </section>
  )
}
