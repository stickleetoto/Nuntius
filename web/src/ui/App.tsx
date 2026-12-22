import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Client, isLost } from '../logic/client.ts'
import { Format, chooseLang, zone, type Lang } from '../logic/text.ts'
import type { Device, Hub, Incident } from '../logic/types.ts'
import { format, parse, type State } from '../logic/url.ts'
import { CompareView } from './CompareView.tsx'
import { AppContext, type App as AppData } from './context.ts'
import { DeviceView } from './DeviceView.tsx'
import { DevicesView } from './DevicesView.tsx'
import { POLL_EVERY, useClock, usePoll } from './hooks.ts'
import { IncidentsView } from './IncidentsView.tsx'
import { Link } from './parts.tsx'

const LANG_KEY = 'nuntius.language'
const NO_HUB: Hub = { api_version: 1, tool_version: '', features: { history: false, incidents: false } }
const NO_DEVICES: Device[] = []
const NO_INCIDENTS: Incident[] = []

/** Storage can be blocked by the browser. The choice then lasts for this page. */
function stored(): string | null {
  try {
    return localStorage.getItem(LANG_KEY)
  } catch {
    return null
  }
}

function useLang(): [Lang, (l: Lang) => void] {
  const [lang, setLang] = useState<Lang>(() => chooseLang(stored(), navigator.languages))
  useEffect(() => {
    document.documentElement.lang = lang
  }, [lang])
  return [lang, (next) => {
    setLang(next)
    try {
      localStorage.setItem(LANG_KEY, next)
    } catch { /* see stored */ }
  }]
}

function useAddress(): [State, (next: State, replace?: boolean) => void] {
  const [state, setState] = useState(() => parse(location.search))
  useEffect(() => {
    const onPop = () => setState(parse(location.search))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const go = useCallback((next: State, replace = false) => {
    history[replace ? 'replaceState' : 'pushState'](null, '', format(next))
    setState(next)
  }, [])
  return [state, go]
}

export function App() {
  const [client] = useState(() => new Client())
  const [lang, setLang] = useLang()
  const [state, go] = useAddress()
  const [refresh, setRefresh] = useState(0)
  const clock = useClock(5000)
  const f = useMemo(() => new Format(lang), [lang])
  const t = f.t

  const hub = usePoll<Hub>('hub', (s) => client.get('/api/v1/hub', s), refresh)
  const list = usePoll<{ devices: Device[] }>('devices', (s) => client.get('/api/v1/devices', s), refresh)
  const recorded = hub.data?.features.incidents === true
  const ongoing = usePoll<{ incidents: Incident[] }>(recorded ? 'ongoing' : null, (s) => client.get('/api/v1/incidents?state=ongoing&limit=500', s), refresh)

  // A sleeping computer gets no error, so silence counts as well.
  const lost = isLost(list.error) || isLost(hub.error) || (list.at !== null && clock - list.at > 3 * POLL_EVERY)
  const hubTime = list.hubTime ?? list.at ?? clock
  const now = lost || list.at === null ? hubTime : hubTime + Math.max(0, clock - list.at)

  const main = useRef<HTMLElement>(null)
  const place = `${state.view} ${state.device ?? ''}`
  const lastPlace = useRef(place)
  useEffect(() => {
    if (lastPlace.current === place) return
    lastPlace.current = place
    window.scrollTo(0, 0)
    main.current?.focus({ preventScroll: true })
  }, [place])

  const ready = list.data !== null && hub.data !== null && (!recorded || ongoing.data !== null || ongoing.error !== null)
  const app: AppData = {
    client, t, f, hub: hub.data ?? NO_HUB, devices: list.data?.devices ?? NO_DEVICES, now, lost, refresh, state, go,
    incidents: recorded ? (ongoing.data?.incidents ?? NO_INCIDENTS) : null, incidentsFailed: recorded && ongoing.error !== null,
  }
  const views = { devices: DevicesView, device: DeviceView, compare: CompareView, incidents: IncidentsView }
  const View = views[state.view]
  const tab = (view: 'devices' | 'incidents' | 'compare', label: string, count?: number) => (
    <li>
      <Link to={{ ...state, view }} current={state.view === view || (view === 'devices' && state.view === 'device')}>
        {label}
        {count ? <span className="count">{count}</span> : null}
      </Link>
    </li>
  )

  return (
    <AppContext value={app}>
      <a className="skip" href="#main" onClick={(e) => { e.preventDefault(); main.current?.focus() }}>{t.skip}</a>
      <header className="top">
        <div className="bar">
          <span className="brand">Nuntius</span>
          <nav aria-label={t.views}>
            <ul>
              {tab('devices', t.devices)}
              {tab('incidents', t.incidents, app.incidents?.length)}
              {tab('compare', t.compare)}
            </ul>
          </nav>
          <div className="tools">
            <span className={lost ? 'updated old' : 'updated'}>{list.at === null ? t.neverUpdated : t.updated(f.timeWithSeconds(hubTime))}</span>
            <button type="button" onClick={() => setRefresh((n) => n + 1)}>{t.refresh}</button>
            <button type="button" lang={lang === 'ko' ? 'en' : 'ko'} onClick={() => setLang(lang === 'ko' ? 'en' : 'ko')}>{lang === 'ko' ? 'English' : '한국어'}</button>
          </div>
        </div>
      </header>
      <div role="alert">
        {lost && (
          <div className="lost">
            <strong>{t.lostTitle}</strong> <span>{list.at === null ? t.lostNothing : t.lostText(f.timeWithSeconds(now))} {t.retrying}</span>
          </div>
        )}
      </div>
      <main id="main" ref={main} tabIndex={-1} className={lost ? 'old' : undefined}>
        {ready && app.incidentsFailed && !lost && <p className="notice">{t.incidentsFailed}</p>}
        {ready ? <View /> : !lost && <p className="quiet">{t.loading}</p>}
      </main>
      <footer>
        <p>{t.footer(app.hub.tool_version, zone(now))} <a href="/licenses.txt">{t.licenses}</a></p>
      </footer>
    </AppContext>
  )
}
