import { useCallback, useEffect, useRef, useState } from 'react'
import type { Answer } from '../logic/client.ts'
import { reuse } from '../logic/reuse.ts'

export const POLL_EVERY = 15_000
const GIVE_UP_AFTER = 10_000

export interface Poll<T> {
  /** The last good answer, also while a newer one fails. */
  data: T | null
  /** Which question data answers. It can lag behind while loading. */
  key: string | null
  /** When data was confirmed, on the clock of this browser. */
  at: number | null
  hubTime: number | null
  error: unknown
}

const NOTHING = { data: null, key: null, at: null, hubTime: null, error: null }

/** Asks again every 15 seconds and when the page becomes visible. A null key asks nothing. */
export function usePoll<T>(key: string | null, load: (signal: AbortSignal) => Promise<Answer<T>>, refresh: number): Poll<T> {
  const [state, setState] = useState<Poll<T>>(NOTHING)
  const latest = useRef(load)
  latest.current = load

  useEffect(() => {
    if (key === null) return
    const stop = new AbortController()
    let timer = 0
    let asking = false
    const ask = async () => {
      if (asking) return
      asking = true
      window.clearTimeout(timer)
      try {
        const { data, hubTime } = await latest.current(AbortSignal.any([stop.signal, AbortSignal.timeout(GIVE_UP_AFTER)]))
        if (stop.signal.aborted) return
        setState((s) => ({ data: reuse(s.data, data), key, at: Date.now(), hubTime, error: null }))
      } catch (error) {
        if (stop.signal.aborted) return
        setState((s) => ({ ...s, error }))
      } finally {
        asking = false
        if (!stop.signal.aborted) timer = window.setTimeout(ask, POLL_EVERY)
      }
    }
    const onVisible = () => {
      if (document.visibilityState === 'visible') void ask()
    }
    document.addEventListener('visibilitychange', onVisible)
    void ask()
    return () => {
      stop.abort()
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [key, refresh])
  return key === null ? NOTHING : state
}

/** Lets relative times move on. */
export function useClock(every: number): number {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), every)
    return () => window.clearInterval(timer)
  }, [every])
  return now
}

/** The width of an element, 0 until it is known. */
export function useWidth(): [(element: Element | null) => void, number] {
  const [width, setWidth] = useState(0)
  const observer = useRef<ResizeObserver | null>(null)
  const ref = useCallback((element: Element | null) => {
    observer.current?.disconnect()
    if (!element) return
    observer.current = new ResizeObserver(([entry]) => entry && setWidth(Math.floor(entry.contentRect.width)))
    observer.current.observe(element)
  }, [])
  return [ref, width]
}
