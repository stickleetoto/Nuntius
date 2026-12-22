import { createContext, useContext } from 'react'
import type { Client } from '../logic/client.ts'
import type { Device, Hub, Incident } from '../logic/types.ts'
import type { Format, Text } from '../logic/text.ts'
import type { State } from '../logic/url.ts'

export interface App {
  client: Client
  t: Text
  f: Format
  hub: Hub
  devices: Device[]
  /** Ongoing incidents, or null when the hub does not record any. */
  incidents: Incident[] | null
  /** The hub records incidents but could not tell which are ongoing. */
  incidentsFailed: boolean
  /** Time of the hub. It stands still while the connection is lost. */
  now: number
  lost: boolean
  /** Grows with every manual refresh. */
  refresh: number
  state: State
  go: (next: State, replace?: boolean) => void
}

export const AppContext = createContext<App | null>(null)

export function useApp(): App {
  const app = useContext(AppContext)
  if (!app) throw new Error('no app')
  return app
}
