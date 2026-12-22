import { useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { zoom, type Span } from '../logic/range.ts'
import { timeTicks } from '../logic/scale.ts'
import { nearest, runs, type Point, type Track } from '../logic/track.ts'
import { useApp } from './context.ts'
import { useWidth } from './hooks.ts'

const LEFT = 46
const RIGHT = 10
const TOP = 10
const BOTTOM = 22
const DRAG_FROM = 8

export type Measure = 'latency' | 'loss'
export type Tone = 'a' | 'b'

export interface Cursor {
  at: number | null
  set: (at: number | null) => void
}

interface Props {
  track: Track
  span: Span
  measure: Measure
  /** Labels of the value axis. Charts that are compared get the same ones. */
  ticks: number[]
  tone: Tone
  cursor: Cursor
  onZoom: (from: number, to: number) => void
  label: string
  /** Periods of incidents. */
  marks: { from: number; to: number }[]
  height: number
}

const VALUE: Record<Measure, (p: Point) => number | null> = { latency: (p) => p.mid, loss: (p) => p.loss }

export function Plot({ track, span, measure, ticks, tone, cursor, onZoom, label, marks, height }: Props) {
  const { t, f, now, state, go } = useApp()
  const [ref, width] = useWidth()
  const start = useRef<number | null>(null)
  const [drag, setDrag] = useState<[number, number] | null>(null)

  const inner = Math.max(width - LEFT - RIGHT, 1)
  const bottom = height - BOTTOM
  const length = span.to - span.from
  const top = ticks[ticks.length - 1]!
  const x = (at: number) => LEFT + ((at - span.from) / length) * inner
  const y = (v: number) => bottom - (v / top) * (bottom - TOP)
  const inside = (at: number) => Math.min(Math.max(at, span.from), span.to)
  const timeAt = (e: PointerEvent<SVGSVGElement>) => {
    const box = e.currentTarget.getBoundingClientRect()
    return inside(span.from + ((e.clientX - box.left - LEFT) / inner) * length)
  }
  const snap = (at: number) => cursor.set(nearest(track, at)?.t ?? at)

  const onDown = (e: PointerEvent<SVGSVGElement>) => {
    if (e.button !== 0) return
    e.currentTarget.setPointerCapture(e.pointerId)
    start.current = timeAt(e)
  }
  const onMove = (e: PointerEvent<SVGSVGElement>) => {
    const at = timeAt(e)
    if (start.current !== null && Math.abs(x(at) - x(start.current)) > DRAG_FROM) setDrag([Math.min(start.current, at), Math.max(start.current, at)])
    snap(at)
  }
  const onUp = (e: PointerEvent<SVGSVGElement>) => {
    if (drag) onZoom(drag[0], drag[1])
    else snap(timeAt(e))
    start.current = null
    setDrag(null)
  }
  const onCancel = () => {
    start.current = null
    setDrag(null)
  }

  const onKey = (e: KeyboardEvent) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    const points = track.points
    const current = cursor.at === null ? points.length : points.findIndex((p) => p.t >= cursor.at!)
    const index = current < 0 ? points.length - 1 : current
    const step = e.shiftKey ? 10 : 1
    const to = (i: number) => cursor.set(points[Math.min(Math.max(i, 0), points.length - 1)]?.t ?? null)
    const resize = (factor: number) => go({ ...state, range: zoom(span, factor, now, cursor.at ?? undefined) }, true)
    switch (e.key) {
      case 'ArrowLeft': to(index - step); break
      case 'ArrowRight': to(cursor.at === null ? 0 : index + step); break
      case 'Home': to(0); break
      case 'End': to(points.length - 1); break
      case '+': case '=': resize(0.5); break
      case '-': resize(2); break
      case 'Escape': cursor.set(null); break
      default: return
    }
    e.preventDefault()
  }

  const value = VALUE[measure]
  const drawn = runs(track.points, value)
  const line = (points: Point[]) => points.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)} ${y(value(p)!).toFixed(1)}`).join('')
  const area = (points: Point[]) => {
    const upper = points.map((p) => `${x(p.t).toFixed(1)} ${y(measure === 'loss' ? p.loss : p.high!).toFixed(1)}`)
    const lower = points.map((p) => `${x(p.t).toFixed(1)} ${y(measure === 'loss' ? 0 : p.low!).toFixed(1)}`).reverse()
    return `M${[...upper, ...lower].join('L')}Z`
  }
  const times = timeTicks(span.from, span.to, Math.floor(inner / 76))
  const dot = drawn.length > 60 ? 1.5 : 3
  const at = cursor.at !== null && cursor.at >= span.from && cursor.at <= span.to ? cursor.at : null
  const picked = at === null ? null : nearest(track, at)

  return (
    <div ref={ref} className="plot" style={{ height }}>
      {width > 0 && (
        <svg
          width={width} height={height} className={`tone-${tone}`} tabIndex={0} role="application" aria-roledescription="chart" aria-label={`${label}. ${t.chartHelp}`}
          onPointerDown={onDown} onPointerMove={onMove} onPointerUp={onUp} onPointerCancel={onCancel}
          onPointerLeave={() => { if (start.current === null) cursor.set(null) }} onKeyDown={onKey}
        >
          <clipPath id={`clip-${tone}-${measure}`}><rect x={LEFT} y={0} width={inner} height={bottom + 1} /></clipPath>
          <g clipPath={`url(#clip-${tone}-${measure})`}>
            {track.gaps.map((g) => (
              <rect key={g.from} className={g.partial ? 'gap partial' : 'gap'} x={x(g.from)} y={TOP} width={Math.max(x(g.to) - x(g.from), 1)} height={bottom - TOP} />
            ))}
          </g>
          {ticks.map((v) => (
            <g key={v}>
              <line className={v === 0 ? 'axis' : 'grid'} x1={LEFT} x2={LEFT + inner} y1={y(v)} y2={y(v)} />
              {track.points.length > 0 && <text x={LEFT - 6} y={y(v) + 4} textAnchor="end">{f.number(v)}</text>}
            </g>
          ))}
          {times.at.map((time) => (
            <text key={time} x={x(time)} y={height - 5} textAnchor={x(time) < LEFT + 24 ? 'start' : x(time) > LEFT + inner - 24 ? 'end' : 'middle'}>
              {times.days || isMidnight(time) ? f.date(time) : f.time(time)}
            </text>
          ))}
          {track.gaps.map((g) => {
            const from = Math.max(x(g.from), LEFT)
            const to = Math.min(x(g.to), LEFT + inner)
            return !g.partial && to - from > 120 && <text key={g.from} x={(from + to) / 2} y={(TOP + bottom) / 2} textAnchor="middle">{t.noData}</text>
          })}
          <g clipPath={`url(#clip-${tone}-${measure})`}>
            {drawn.map((r) => r.length > 1 && <path key={`a${r[0]!.t}`} className="area" d={area(r)} />)}
            {drawn.map((r) => r.length > 1
              ? <path key={r[0]!.t} className="line" d={line(r)} />
              : <circle key={r[0]!.t} className="dot" cx={x(r[0]!.t)} cy={y(value(r[0]!)!)} r={dot} />)}
            {measure === 'latency' && track.points.map((p) => p.mid === null && <line key={p.t} className="failed" x1={x(p.t)} x2={x(p.t)} y1={bottom - 7} y2={bottom} />)}
            {marks.map((m) => <rect key={m.from} className="mark" x={x(m.from)} y={2} width={Math.max(x(m.to) - x(m.from), 3)} height={4} />)}
            {drag && <rect className="drag" x={x(drag[0])} y={TOP} width={x(drag[1]) - x(drag[0])} height={bottom - TOP} />}
            {at !== null && <line className="cursor" x1={x(at)} x2={x(at)} y1={TOP} y2={bottom} />}
            {picked && value(picked) !== null && <circle className="picked" cx={x(picked.t)} cy={y(value(picked)!)} r={4.5} />}
          </g>
        </svg>
      )}
    </div>
  )
}

function isMidnight(at: number): boolean {
  const d = new Date(at)
  return d.getHours() === 0 && d.getMinutes() === 0
}
