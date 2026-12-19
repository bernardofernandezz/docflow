import { useId } from 'react'

/**
 * Edge-to-edge area chart for card footers. The SVG stretches to the card width;
 * markers and the label are HTML so they stay round and crisp at any aspect ratio.
 */
export default function AreaChart(props: {
  values: number[]
  labels: string[]
  tone: 'neutral' | 'danger'
  formatPeak: (v: number) => string
}) {
  const gid = useId()
  const { values } = props
  if (values.length === 0) return <div className="area-chart" aria-hidden />  // stats still loading
  const max = Math.max(...values, 0)
  const n = values.length
  // Keep a little headroom above the peak and a floor so zero isn't the card edge.
  const pt = (v: number, i: number) => ({
    x: n > 1 ? 3 + (i / (n - 1)) * 94 : 50,
    y: max > 0 ? 88 - (v / max) * 62 : 86,
  })
  const pts = values.map(pt)
  // Markers sit inside a 3% inset; the line runs flat out to both card edges.
  const edged = pts.length ? [{ x: 0, y: pts[0].y }, ...pts, { x: 100, y: pts[pts.length - 1].y }] : []
  const line = edged.map((p, i) => `${i ? 'L' : 'M'}${p.x},${p.y}`).join(' ')
  const area = `${line} L100,100 L0,100 Z`

  const peakIdx = max > 0 ? values.lastIndexOf(max) : -1
  const lastIdx = n - 1
  const markers = [...new Set([peakIdx, lastIdx].filter((i) => i >= 0))]
  const peak = peakIdx >= 0 ? pts[peakIdx] : undefined

  return (
    <div className={`area-chart ${props.tone}`} role="img" aria-label={describe(props)}>
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden>
        <defs>
          <linearGradient id={gid} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" className="fill-top" />
            <stop offset="1" className="fill-bottom" />
          </linearGradient>
        </defs>
        <path d={area} fill={`url(#${gid})`} />
        <path d={line} className="line" vectorEffect="non-scaling-stroke" />
      </svg>
      {markers.map((i) => (
        <span key={i} className="marker" style={{ left: `${pts[i].x}%`, top: `${pts[i].y}%` }} />
      ))}
      {peak && max > 0 && (
        <span
          className={`peak-label${peak.x > 70 ? ' left' : ''}`}
          style={{ left: `${peak.x}%`, top: `${peak.y}%` }}
        >
          pico {props.formatPeak(max)}
        </span>
      )}
    </div>
  )
}

function describe(p: { values: number[]; labels: string[]; formatPeak: (v: number) => string }) {
  const max = Math.max(...p.values, 0)
  if (max === 0) return 'Nenhum registro nos últimos 14 dias'
  const day = p.labels[p.values.lastIndexOf(max)] ?? ''
  return `Últimos 14 dias; pico de ${p.formatPeak(max)} em ${day}`
}
