type Item = Record<string, unknown>

const isObject = (v: unknown): v is Item => typeof v === 'object' && v !== null && !Array.isArray(v)

const keyOf = (v: unknown): unknown => (isObject(v) ? (v.device_id ?? v.incident_id ?? v.hour ?? v.at) : undefined)

/**
 * Returns next, but keeps every part of prev that did not change. The page
 * then only renders what is new.
 */
export function reuse<T>(prev: unknown, next: T): T {
  if (Object.is(prev, next)) return next
  if (Array.isArray(prev) && Array.isArray(next)) {
    const known = new Map(prev.map((v) => [keyOf(v), v]))
    const out = next.map((v, i) => {
      const key = keyOf(v)
      return reuse(key === undefined ? prev[i] : known.get(key), v)
    })
    return out.length === prev.length && out.every((v, i) => Object.is(v, prev[i])) ? (prev as T) : (out as T)
  }
  if (isObject(prev) && isObject(next)) {
    const names = Object.keys(next)
    const out: Item = {}
    let same = names.length === Object.keys(prev).length
    for (const name of names) {
      out[name] = reuse(prev[name], next[name])
      same &&= name in prev && Object.is(out[name], prev[name])
    }
    return same ? (prev as T) : (out as T)
  }
  return next
}
