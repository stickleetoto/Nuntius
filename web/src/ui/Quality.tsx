import { useEffect, useMemo, useState } from 'react'
import { iso, query, type Client } from '../logic/client.ts'
import { DAY, PRESETS, fixed, resolve, shift, wholeHours, zoom, type Span } from '../logic/range.ts'
import { valueTicks } from '../logic/scale.ts'
import { fromHourly, fromRaw, nearest, totals, type Track } from '../logic/track.ts'
import type { Device, HourlyPoint, Incident, RawPoint, Series } from '../logic/types.ts'
import { useApp } from './context.ts'
import { usePoll } from './hooks.ts'
import { Time } from './parts.tsx'
import { Plot, type Cursor, type Measure, type Tone } from './Plot.tsx'

const RAW_PAGE = 5000
const RAW_PAGES = 4

interface Loaded {
  raw: RawPoint[] | null
  hours: HourlyPoint[] | null
  truncated: boolean
  damaged: number
}

async function loadPoints(client: Client, device: string, series: Series, span: Span, signal: AbortSignal) {
  const of = { target: series.target, metric: series.metric, unit: series.unit, ...(series.family ? { family: series.family } : {}) }
  const path = `/api/v1/devices/${device}`
  if (!span.raw) {
    const { from, to } = wholeHours(span)
    const answer = await client.get<{ points: HourlyPoint[] }>(`${path}/hourly${query({ ...of, from: iso(from), to: iso(to) })}`, signal)
    return { data: { raw: null, hours: answer.data.points, truncated: false, damaged: 0 } satisfies Loaded, hubTime: answer.hubTime }
  }
  const raw: RawPoint[] = []
  let cursor: string | null = null
  let hubTime: number | null = null
  let damaged = 0
  for (let page = 0; page < RAW_PAGES && (page === 0 || cursor); page++) {
    const params: Record<string, string> = { ...of, from: iso(span.from), to: iso(span.to), limit: String(RAW_PAGE), ...(cursor ? { cursor } : {}) }
    const answer: { data: { points: RawPoint[]; next_cursor: string | null; damaged_entries: number }; hubTime: number | null } = await client.get(`${path}/measurements${query(params)}`, signal)
    raw.push(...answer.data.points)
    damaged = Math.max(damaged, answer.data.damaged_entries)
    cursor = answer.data.next_cursor
    hubTime = answer.hubTime
  }
  return { data: { raw, hours: null, truncated: cursor !== null, damaged } satisfies Loaded, hubTime }
}

export interface Loading {
  track: Track
  truncated: boolean
  damaged: number
  /** The points belong to an earlier question or are not there yet. */
  pending: boolean
  failed: boolean
}

export function useTrack(device: string | null, series: Series | null, span: Span): Loading {
  const { client, refresh, now } = useApp()
  const key = device && series ? JSON.stringify([device, series, span]) : null
  const poll = usePoll<Loaded>(key, (signal) => loadPoints(client, device!, series!, span, signal), refresh)
  // One step per minute is enough to tell a gap from the present.
  const minute = Math.floor(now / 60_000) * 60_000
  const track = useMemo<Track>(() => {
    if (poll.data?.hours) return fromHourly(poll.data.hours, span.from, span.to, minute)
    if (poll.data?.raw) return fromRaw(poll.data.raw, span.from, span.to, minute)
    return { points: [], gaps: [] }
  }, [poll.data, span.from, span.to, minute])
  return { track, truncated: poll.data?.truncated ?? false, damaged: poll.data?.damaged ?? 0, pending: poll.key !== key, failed: poll.error !== null }
}

/** Lists series of the last 30 days too, so a silent device keeps its targets. */
export function useSeries(device: string | null, span: Span) {
  const { client, refresh } = useApp()
  const { from, to } = wholeHours({ ...span, from: Math.min(span.from, span.to - 30 * DAY) })
  const path = device && `/api/v1/devices/${device}/series${query({ from: iso(from), to: iso(to) })}`
  return usePoll<{ series: Series[] }>(path, (signal) => client.get(path!, signal), refresh)
}

/** Incidents of a device that touch the period, recovered ones included. */
export function useIncidents(device: string, span: Span) {
  const { client, refresh, hub } = useApp()
  const path = hub.features.incidents ? `/api/v1/incidents${query({ device, from: iso(span.from), to: iso(span.to) })}` : null
  return usePoll<{ incidents: Incident[] }>(path, (signal) => client.get(path!, signal), refresh)
}

export const seriesName = (s: Series, all: Series[]): string =>
  [s.target, s.family, all.some((o) => o.target === s.target && (o.metric !== s.metric || o.unit !== s.unit)) ? `${s.metric}, ${s.unit}` : null].filter(Boolean).join(' · ')

export function TimeBar({ span }: { span: Span }) {
  const { t, state, go, now } = useApp()
  const range = state.range
  const set = (next: typeof range) => go({ ...state, range: next })
  return (
    <div className="timebar">
      <div role="group" aria-label={t.range} className="joined">
        {PRESETS.map((hours) => (
          <button key={hours} type="button" aria-pressed={range.kind === 'last' && range.hours === hours} onClick={() => set({ kind: 'last', hours })}>{t.rangeName(hours)}</button>
        ))}
      </div>
      <div className="joined">
        <button type="button" onClick={() => set(shift(span, -0.5, now))}>{t.earlier}</button>
        <button type="button" onClick={() => set(shift(span, 0.5, now))} disabled={span.to >= now}>{t.later}</button>
      </div>
      <div className="joined">
        <button type="button" onClick={() => set(zoom(span, 0.5, now))}>{t.zoomIn}</button>
        <button type="button" onClick={() => set(zoom(span, 2, now))}>{t.zoomOut}</button>
      </div>
      <p>
        <Time at={span.from} /> – <Time at={span.to} />
        {range.kind === 'fixed' && <> <button type="button" onClick={() => set({ kind: 'last', hours: 24 })}>{t.live}</button></>}
      </p>
    </div>
  )
}

export interface Subject {
  device: Device
  tone: Tone
  loading: Loading
  incidents: Incident[]
}

/** Latency and loss below each other. All plots share the period and the cursor. */
export function Charts({ subjects, series, span }: { subjects: Subject[]; series: Series; span: Span }) {
  const { t, state, go, now } = useApp()
  const [at, setAt] = useState<number | null>(null)
  const cursor: Cursor = { at, set: setAt }
  const spanKey = `${span.from} ${span.to}`
  useEffect(() => setAt(null), [spanKey])

  const points = subjects.flatMap((s) => s.loading.track.points)
  const highest = points.reduce((max, p) => Math.max(max, p.high ?? 0), 0)
  const mostLost = points.reduce((max, p) => Math.max(max, p.loss), 0)
  const isTime = series.unit === 'ms' || series.unit === 's'
  const has = {
    gap: subjects.some((s) => s.loading.track.gaps.some((g) => !g.partial)),
    partial: subjects.some((s) => s.loading.track.gaps.some((g) => g.partial)),
    failed: points.some((p) => p.mid === null),
    incident: subjects.some((s) => s.incidents.length > 0),
  }
  const pending = subjects.some((s) => s.loading.pending)

  const charts = (measure: Measure, title: string, ticks: number[]) => (
    <div className="measure">
      <h3>{title}</h3>
      {subjects.map((s) => (
        <div key={s.tone}>
          {subjects.length > 1 && <p className="key"><span className={`swatch tone-${s.tone}`} />{s.device.alias}</p>}
          <Plot
            track={s.loading.track} span={span} measure={measure} ticks={ticks} tone={s.tone} cursor={cursor}
            onZoom={(from, to) => go({ ...state, range: fixed(from, to, now) })}
            label={t.chartLabel(measure === 'loss' ? t.loss : isTime ? t.latency : series.metric, s.device.alias, series.target)}
            marks={s.incidents.map((i) => ({ from: Date.parse(i.opened_at), to: i.recovered_at ? Date.parse(i.recovered_at) : i.no_data ? Date.parse(i.last_seen_at) : now }))}
            height={measure === 'latency' ? 190 : 120}
          />
        </div>
      ))}
    </div>
  )

  return (
    <div className={pending ? 'charts pending' : 'charts'} aria-busy={pending}>
      {subjects.some((s) => s.loading.failed) && <p className="notice">{t.failed}</p>}
      {subjects.some((s) => s.loading.truncated) && <p className="notice">{t.truncated}</p>}
      <Readout subjects={subjects} at={at} unit={series.unit} span={span} />
      {charts('latency', `${isTime ? t.latency : series.metric}, ${series.unit}`, valueTicks(highest))}
      {charts('loss', `${t.loss}, ${t.lossUnit}`, valueTicks(Math.min(100, Math.max(mostLost, 4))))}
      <ul className="legend">
        <li><span className="sample line" />{t.median}</li>
        <li><span className="sample area" />{t.spread(span.raw)}</li>
        {has.gap && <li><span className="sample gap" />{t.noData}</li>}
        {has.partial && <li><span className="sample gap partial" />{t.partial}</li>}
        {has.failed && <li><span className="sample failed" />{t.allFailed}</li>}
        {has.incident && <li><span className="sample mark" />{t.ongoingIncident}</li>}
      </ul>
      <p className="quiet">{span.raw ? t.perMeasurement : t.perHour}. {t.chartHelp}</p>
      {subjects.map((s) => s.loading.damaged > 0 && <p key={s.tone} className="quiet">{t.damaged(s.loading.damaged)}</p>)}
      {subjects.map((s) => <PointTable key={s.tone} subject={s} unit={series.unit} span={span} named={subjects.length > 1} />)}
    </div>
  )
}

/** Says in words what is under the cursor, or sums up the period. */
function Readout({ subjects, at, unit, span }: { subjects: Subject[]; at: number | null; unit: string; span: Span }) {
  const { t, f } = useApp()
  return (
    <dl className="readout" aria-live="polite">
      {subjects.map(({ device, tone, loading: { track } }) => {
        const p = at === null ? null : nearest(track, at)
        const sum = totals(track)
        return (
          <div key={tone}>
            <dt>
              {subjects.length > 1 && <><span className={`swatch tone-${tone}`} />{device.alias} </>}
              {at === null ? t.inPeriod : <Time at={p?.label ?? at} />}
            </dt>
            {at !== null && !p && <dd>{t.noDataHere}</dd>}
            {p && (
              <>
                <dd>{p.mid === null ? <strong>{t.allFailed}</strong> : <><strong>{f.number(p.mid)} {unit}</strong> {t.median}, {f.number(p.high!)} {span.raw ? t.highest : t.p95}</>}</dd>
                <dd><strong>{f.percent(p.loss)}</strong> {t.loss} ({t.failedOf(p.failed, p.attempts)})</dd>
                {p.missingSeconds >= 60 && <dd>{t.missingMinutes(Math.round(p.missingSeconds / 60))}</dd>}
              </>
            )}
            {at === null && (sum.attempts === 0 ? <dd>{t.noSeries}</dd> : <dd><strong>{f.percent((100 * sum.failed) / sum.attempts)}</strong> {t.loss} ({t.failedOf(sum.failed, sum.attempts)})</dd>)}
          </div>
        )
      })}
    </dl>
  )
}

const ROWS = 200

function PointTable({ subject, unit, span, named }: { subject: Subject; unit: string; span: Span; named: boolean }) {
  const { t, f } = useApp()
  const [open, setOpen] = useState(false)
  const [rows, setRows] = useState(ROWS)
  const points = subject.loading.track.points
  if (points.length === 0) return null
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{t.asTable}{named && `: ${subject.device.alias}`}</summary>
      {open && (
        <>
          <table className="points">
            <thead>
              <tr>
                <th scope="col">{t.time}</th>
                <th scope="col">{t.median}, {unit}</th>
                <th scope="col">{span.raw ? t.highest : t.p95}, {unit}</th>
                <th scope="col">{t.loss}</th>
                <th scope="col">{t.attempts}</th>
              </tr>
            </thead>
            <tbody>
              {points.slice(-rows).reverse().map((p) => (
                <tr key={p.t}>
                  <th scope="row">{f.dateTime(p.label)}</th>
                  <td>{p.mid === null ? t.allFailed : f.number(p.mid)}</td>
                  <td>{p.high === null ? '–' : f.number(p.high)}</td>
                  <td>{f.percent(p.loss)}</td>
                  <td>{p.attempts}{p.missingSeconds >= 60 && <small> {t.missingMinutes(Math.round(p.missingSeconds / 60))}</small>}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {rows < points.length && <button type="button" onClick={() => setRows((n) => n + ROWS)}>{t.more}</button>}
        </>
      )}
    </details>
  )
}

export function useSpan(): Span {
  const { state, now } = useApp()
  const { from, to, raw } = resolve(state.range, now)
  return useMemo(() => ({ from, to, raw }), [from, to, raw])
}
