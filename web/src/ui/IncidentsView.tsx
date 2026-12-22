import { useState } from 'react'
import { query } from '../logic/client.ts'
import { HOUR, fixed } from '../logic/range.ts'
import type { Incident } from '../logic/types.ts'
import type { State } from '../logic/url.ts'
import { useApp } from './context.ts'
import { usePoll } from './hooks.ts'
import { IncidentStateBadge, Link, Time, deviceLink } from './parts.tsx'

/** The graph of an incident with one hour before and after it. */
export function incidentLink(state: State, i: Incident, now: number): State {
  const ongoing = i.state !== 'recovered' && !i.no_data
  const end = ongoing ? now : Date.parse(i.recovered_at ?? i.last_seen_at) + HOUR
  return { ...deviceLink(state, i.device_id), series: { target: i.target }, range: fixed(Date.parse(i.opened_at) - HOUR, end, now) }
}

export function IncidentsView() {
  const { t, incidents, incidentsFailed } = useApp()
  return (
    <>
      <h1>{t.incidents}</h1>
      {incidents === null ? <><p>{t.incidentsMissing}</p><p className="quiet">{t.incidentsMissingHelp}</p></> : (
        <>
          <section aria-labelledby="ongoing">
            <h2 id="ongoing">{t.ongoing} <small>{incidents.length}</small></h2>
            {incidents.length === 0 ? <p className="quiet">{incidentsFailed ? t.failed : t.noOngoing}</p> : <IncidentTable list={incidents} />}
          </section>
          <Recovered />
        </>
      )}
    </>
  )
}

const PAGE = 100

function Recovered() {
  const { t, client, refresh } = useApp()
  const [pages, setPages] = useState(1)
  const poll = usePoll<{ list: Incident[]; more: boolean }>(`recovered ${pages}`, async (signal) => {
    const list: Incident[] = []
    let cursor: string | null = null
    let hubTime: number | null = null
    for (let i = 0; i < pages && (i === 0 || cursor); i++) {
      const params: Record<string, string> = { state: 'recovered', limit: String(PAGE) }
      if (cursor) params.cursor = cursor
      const answer = await client.get<{ incidents: Incident[]; next_cursor: string | null }>('/api/v1/incidents' + query(params), signal)
      list.push(...answer.data.incidents)
      cursor = answer.data.next_cursor
      hubTime = answer.hubTime
    }
    return { data: { list, more: cursor !== null }, hubTime }
  }, refresh)
  return (
    <section aria-labelledby="recovered">
      <h2 id="recovered">{t.recovered}</h2>
      {poll.data === null ? <p className="quiet">{poll.error ? t.failed : t.loading}</p>
        : poll.data.list.length === 0 ? <p className="quiet">{t.noRecovered}</p>
        : <IncidentTable list={poll.data.list} />}
      {poll.data?.more && <button type="button" onClick={() => setPages((n) => n + 1)}>{t.more}</button>}
    </section>
  )
}

export function IncidentTable({ list, here = false }: { list: Incident[]; here?: boolean }) {
  const { t, f, devices, now, state } = useApp()
  return (
    <table className="list incidents" role="table">
      <thead role="rowgroup">
        <tr role="row">
          <th role="columnheader" scope="col">{t.state}</th>
          <th role="columnheader" scope="col">{here ? t.target : t.device}</th>
          <th role="columnheader" scope="col">{t.rule}</th>
          <th role="columnheader" scope="col">{t.since}</th>
          <th role="columnheader" scope="col">{t.lasted}</th>
        </tr>
      </thead>
      <tbody role="rowgroup">
        {list.map((i) => {
          const device = devices.find((d) => d.device_id === i.device_id)
          const opened = Date.parse(i.opened_at)
          const end = i.recovered_at ? Date.parse(i.recovered_at) : i.no_data ? Date.parse(i.last_seen_at) : now
          return (
            <tr role="row" key={i.incident_id}>
              <td role="cell" className="c-state"><IncidentStateBadge incident={i} /></td>
              <td role="cell" className="c-name">
                {here ? i.target : <><span className="name">{device?.alias ?? t.goneDevice}</span><small>{i.target}</small></>}
              </td>
              <td role="cell" className="c-platform">{i.rule}</td>
              <td role="cell" className="c-last">
                {device ? <Link to={incidentLink(state, i, now)} label={`${t.openGraph}: ${device.alias}, ${i.target}, ${f.dateTime(opened)}`}><Time at={opened} /></Link> : <Time at={opened} />}
              </td>
              <td role="cell" className="c-notes">
                {f.duration(end - opened)}
                {i.no_data && `, ${t.noDataNow}, ${t.lastSeen(f.dateTime(Date.parse(i.last_seen_at)))}`}
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
