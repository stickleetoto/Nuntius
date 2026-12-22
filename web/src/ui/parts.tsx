import type { MouseEvent, ReactNode } from 'react'
import type { Device, Incident } from '../logic/types.ts'
import { categoryOf } from '../logic/devices.ts'
import { format, type Category, type State } from '../logic/url.ts'
import { useApp } from './context.ts'

// Every state has its own outline, so it can be told apart without colour.
const SHAPES: Record<Category | 'incident' | 'recovered', ReactNode> = {
  ok: <><circle cx="8" cy="8" r="6.2" /><path d="M5.2 8.2l2 2 3.6-4" /></>,
  late: <><path d="M8 1.8l6.4 11.6H1.6z" /><path d="M8 6v3.4M8 11.4v.1" /></>,
  missing: <><rect x="2" y="2" width="12" height="12" rx="1.5" fill="currentColor" /><path d="M5.4 5.4l5.2 5.2m0-5.2l-5.2 5.2" className="inverse" /></>,
  unknown: <><circle cx="8" cy="8" r="6.2" strokeDasharray="2.6 2.2" /><path d="M6.3 6.4a1.8 1.8 0 113 1.4c-.8.6-1.3.9-1.3 1.6M8 11.4v.1" /></>,
  revoked: <><circle cx="8" cy="8" r="6.2" /><path d="M4.8 8h6.4" /></>,
  incident: <><path d="M8 1.2L14.8 8 8 14.8 1.2 8z" /><path d="M8 4.8v3.8M8 10.9v.1" /></>,
  recovered: <><path d="M8 1.2L14.8 8 8 14.8 1.2 8z" /><path d="M5.6 8.2l1.7 1.7 3-3.4" /></>,
}

export function Icon({ shape }: { shape: keyof typeof SHAPES }) {
  return <svg className={`icon ${shape}`} viewBox="0 0 16 16" aria-hidden="true">{SHAPES[shape]}</svg>
}

/** While the connection is lost, a state always carries the time it is from. */
export function DeviceState({ device }: { device: Device }) {
  const { t, f, lost, now } = useApp()
  const label = t.connection[device.connection] ?? t.unknown
  return (
    <span className={lost ? 'badge old' : 'badge'}>
      <Icon shape={categoryOf(device)} />
      {lost ? t.asOf(label, f.time(now)) : label}
    </span>
  )
}

export function IncidentStateBadge({ incident }: { incident: Incident }) {
  const { t, f, lost, now } = useApp()
  const label = t.incidentState[incident.state] ?? t.unknown
  return (
    <span className={lost ? 'badge old' : 'badge'}>
      <Icon shape={incident.state === 'recovered' ? 'recovered' : 'incident'} />
      {lost ? t.asOf(label, f.time(now)) : label}
    </span>
  )
}

interface LinkProps {
  to: State
  children: ReactNode
  className?: string
  current?: boolean
  label?: string
}

/** A real address, so it can be opened in a new tab or copied. */
export function Link({ to, children, className, current, label }: LinkProps) {
  const { go } = useApp()
  const onClick = (e: MouseEvent) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    go(to)
  }
  return (
    <a href={format(to)} onClick={onClick} className={className} aria-current={current ? 'page' : undefined} aria-label={label}>
      {children}
    </a>
  )
}

export function Time({ at, children }: { at: number; children?: ReactNode }) {
  const { f } = useApp()
  return <time dateTime={new Date(at).toISOString()}>{children ?? f.dateTime(at)}</time>
}

/** null reads as "Unknown", never as zero or as an empty cell. */
export function Known({ value }: { value: ReactNode | null }) {
  const { t } = useApp()
  return value === null ? <span className="unknown-value">{t.unknown}</span> : <>{value}</>
}

export function deviceLink(state: State, id: string): State {
  return { ...state, view: 'device', device: id, other: null, series: null }
}
