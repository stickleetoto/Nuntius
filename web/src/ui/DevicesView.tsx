import { memo, useMemo, useState } from 'react'
import { affected, countGroups, filterDevices, silentSince, sortDevices, type Affected } from '../logic/devices.ts'
import type { Device } from '../logic/types.ts'
import { START, type Category, type Filter, type Sort } from '../logic/url.ts'
import { useApp } from './context.ts'
import { incidentLink } from './IncidentsView.tsx'
import { DeviceState, Icon, IncidentStateBadge, Known, Link, Time, deviceLink } from './parts.tsx'

const CATEGORIES: Category[] = ['ok', 'late', 'missing', 'unknown', 'revoked']
const FIRST = 6

export function DevicesView() {
  const { t, f, devices, incidents, now, lost, state, go } = useApp()
  const filter = state.filter
  const set = (change: Partial<Filter>, replace = false) => go({ ...state, filter: { ...filter, ...change } }, replace)
  const shown = useMemo(() => filterDevices(devices, filter), [devices, filter])
  const problems = useMemo(() => affected(shown, incidents ?? []), [shown, incidents])
  const active = shown.filter((d) => d.connection !== 'revoked').length
  const never = shown.filter((d) => d.connection === 'never_reported').length
  const filtered = filter.group !== null || filter.state !== null || filter.text !== ''

  let headline = t.headlineFine(active)
  if (devices.length === 0) headline = t.headlineEmpty
  else if (shown.length === 0) headline = t.headlineNoMatch
  else if (problems.length > 0) headline = t.headlineAffected(problems.length)
  else if (never > 0 || active === 0) headline = t.shown(shown.length, devices.length)

  return (
    <>
      <h1>{lost ? t.asOf(headline, f.time(now)) : headline}</h1>
      {devices.length === 0 ? <p className="quiet">{t.emptyHelp}</p> : (
        <>
          {never > 0 && <p className="quiet">{t.neverReported(never)}</p>}
          <Filters devices={devices} set={set} filtered={filtered} />
          {problems.length > 0 && <Problems list={problems} />}
          {shown.length > 0 && <Groups shown={shown} set={set} />}
          {shown.length > 0 && <List shown={shown} set={set} />}
        </>
      )}
    </>
  )
}

function Filters({ devices, set, filtered }: { devices: Device[]; set: (c: Partial<Filter>, replace?: boolean) => void; filtered: boolean }) {
  const { t, state } = useApp()
  const { group, state: category, text } = state.filter
  const groups = [...new Set(devices.map((d) => d.group ?? ''))].sort((a, b) => Number(a === '') - Number(b === '') || a.localeCompare(b))
  if (group !== null && !groups.includes(group)) groups.push(group)
  return (
    <form className="filters" role="search" aria-label={t.filters} onSubmit={(e) => e.preventDefault()}>
      <label>
        {t.group}
        <select value={group === null ? 'all' : '=' + group} onChange={(e) => set({ group: e.target.value === 'all' ? null : e.target.value.slice(1) })}>
          <option value="all">{t.allGroups}</option>
          {groups.map((g) => <option key={g} value={'=' + g}>{g || t.noGroup}</option>)}
        </select>
      </label>
      <label>
        {t.state}
        <select value={category ?? ''} onChange={(e) => set({ state: (e.target.value || null) as Category | null })}>
          <option value="">{t.allStates}</option>
          {CATEGORIES.map((c) => <option key={c} value={c}>{t.category[c]}</option>)}
        </select>
      </label>
      <label className="grow">
        {t.name}
        <input type="search" value={text} maxLength={64} placeholder={t.find} onChange={(e) => set({ text: e.target.value }, true)} />
      </label>
      {filtered && <button type="button" onClick={() => set({ ...START.filter, sort: state.filter.sort })}>{t.clear}</button>}
    </form>
  )
}

function Problems({ list }: { list: Affected[] }) {
  const { t } = useApp()
  const [all, setAll] = useState(false)
  const visible = all ? list : list.slice(0, FIRST)
  return (
    <section aria-labelledby="affected">
      <h2 id="affected">{t.affected}</h2>
      <ul className="problems">
        {visible.map((p) => <Problem key={p.device.device_id} problem={p} />)}
      </ul>
      {visible.length < list.length && <button type="button" onClick={() => setAll(true)}>{t.showAll(list.length)}</button>}
    </section>
  )
}

function Problem({ problem: { device, connection, incidents } }: { problem: Affected }) {
  const { t, f, now, state } = useApp()
  const last = silentSince(device)
  const age = f.duration(now - last)
  return (
    <li>
      <Link className="name" to={deviceLink(state, device.device_id)}>{device.alias}</Link>
      <ul>
        {connection && (
          <li>
            <DeviceState device={device} />
            <span>
              {connection === 'missing' && t.noReportSince(f.dateTime(last), age)}
              {connection === 'delayed' && t.lateSince(f.dateTime(last), age)}
              {connection === 'uncertain' && t.uncertainSince}
            </span>
          </li>
        )}
        {incidents.map((i) => {
          const opened = Date.parse(i.opened_at)
          return (
            <li key={i.incident_id}>
              <IncidentStateBadge incident={i} />
              <span>
                <Link to={incidentLink(state, i, now)}>{t.incidentSince(i.rule, i.target, f.dateTime(opened), f.duration(now - opened))}</Link>
                {i.no_data && `, ${t.noDataNow}`}
              </span>
            </li>
          )
        })}
      </ul>
    </li>
  )
}

function Groups({ shown, set }: { shown: Device[]; set: (c: Partial<Filter>) => void }) {
  const { t } = useApp()
  const groups = countGroups(shown)
  const used = CATEGORIES.filter((c) => c !== 'revoked' || groups.some((g) => g.counts.revoked > 0))
  // Narrow screens have no room for a header row and show this beside each number.
  const label = (c: Category) => <span className="inline-label" aria-hidden="true"><Icon shape={c} />{t.category[c]}</span>
  const sum = (c: Category) => groups.reduce((n, g) => n + g.counts[c], 0)
  return (
    <section aria-labelledby="groups">
      <h2 id="groups">{t.byGroup}</h2>
      <table className="groups" role="table">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">{t.group}</th>
            {used.map((c) => <th role="columnheader" key={c} scope="col"><Icon shape={c} />{t.category[c]}</th>)}
            <th role="columnheader" scope="col">{t.total}</th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          {groups.map((g) => (
            <tr role="row" key={g.group}>
              <th role="rowheader" scope="row">{g.group || t.noGroup}</th>
              {used.map((c) => (
                <td role="cell" key={c} className={g.counts[c] === 0 ? 'none' : undefined}>
                  {label(c)}
                  {g.counts[c] === 0 ? <span className="zero">0</span> : (
                    <button type="button" className="number" aria-label={t.showOnly(t.category[c], g.group || t.noGroup, g.counts[c])} onClick={() => set({ group: g.group, state: c })}>
                      {g.counts[c]}
                    </button>
                  )}
                </td>
              ))}
              <td role="cell"><span className="inline-label" aria-hidden="true">{t.total}</span>{g.total}</td>
            </tr>
          ))}
        </tbody>
        {groups.length > 1 && (
          <tfoot role="rowgroup">
            <tr role="row">
              <th role="rowheader" scope="row">{t.total}</th>
              {used.map((c) => <td role="cell" key={c} className={sum(c) === 0 ? 'none' : undefined}>{label(c)}{sum(c)}</td>)}
              <td role="cell">{shown.length}</td>
            </tr>
          </tfoot>
        )}
      </table>
    </section>
  )
}

function List({ shown, set }: { shown: Device[]; set: (c: Partial<Filter>) => void }) {
  const { t, f, devices, incidents, now, state } = useApp()
  const sort = state.filter.sort
  const sorted = useMemo(() => sortDevices(shown, sort), [shown, sort])
  const column = (name: Sort, label: string) => (
    <th role="columnheader" scope="col" aria-sort={sort === name ? 'ascending' : undefined}>
      <button type="button" className="sort" aria-label={t.sortBy(label)} onClick={() => set({ sort: name })}>{label}</button>
    </th>
  )
  return (
    <section aria-labelledby="list">
      <div className="heading">
        <h2 id="list">{t.list} <small>{t.shown(shown.length, devices.length)}</small></h2>
        <button type="button" aria-pressed={sort === 'silent'} onClick={() => set({ sort: sort === 'silent' ? 'attention' : 'silent' })}>{t.silentFirst}</button>
      </div>
      {/* Explicit roles keep the table a table when narrow screens lay it out as cards. */}
      <table className="list" role="table">
        <thead role="rowgroup">
          <tr role="row">
            {column('attention', t.state)}
            {column('name', t.device)}
            {column('platform', t.platform)}
            {column('silent', t.lastReport)}
            <th role="columnheader" scope="col">{t.notes}</th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          {sorted.map((d) => (
            <Row
              key={d.device_id}
              device={d}
              age={d.last_received_at ? f.age(now - silentSince(d)) : t.added(f.duration(now - silentSince(d)))}
              expired={d.certificate_not_after !== null && d.connection !== 'revoked' && Date.parse(d.certificate_not_after) < now}
              incidents={incidents?.filter((i) => i.device_id === d.device_id).length ?? 0}
            />
          ))}
        </tbody>
      </table>
    </section>
  )
}

/** Renders again only when the device or its age changed. */
const Row = memo(function Row({ device: d, age, expired, incidents }: { device: Device; age: string; expired: boolean; incidents: number }) {
  const { t, f, state } = useApp()
  const notes = [
    incidents > 0 && t.openIncidents(incidents),
    d.clock_warning && t.clockWarning(f.duration(Math.abs(d.clock_offset_seconds ?? 0) * 1000)),
    expired && t.certificateExpired,
  ].filter(Boolean)
  return (
    <tr role="row">
      <td role="cell" className="c-state"><DeviceState device={d} /></td>
      <td role="cell" className="c-name">
        <Link className="name" to={deviceLink(state, d.device_id)}>{d.alias}</Link>
        <small>{d.group ?? t.noGroup}</small>
      </td>
      <td role="cell" className="c-platform"><Known value={d.os && `${d.os}/${d.arch ?? '?'}`} /></td>
      <td role="cell" className="c-last">
        {d.last_received_at ? <Time at={Date.parse(d.last_received_at)} /> : t.never} <small>{age}</small>
      </td>
      <td role="cell" className="c-notes">{notes.join('. ')}</td>
    </tr>
  )
})
