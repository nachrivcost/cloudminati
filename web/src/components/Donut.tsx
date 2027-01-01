import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { num } from '../i18n'

// to, when set, is where a click on the slice or its legend row leads.
export type Slice = { key: string; label: string; value: number; color: string; to?: string }

type Props = {
  slices: Slice[]
  size?: number
  thickness?: number
  // center is the headline shown when no slice is hovered.
  center?: { value: string; label: string }
  legend?: 'full' | 'compact' | 'none'
  ariaLabel: string
}

const pct = (v: number, total: number) => (total ? Math.round((v * 100) / total) : 0)

function arc(cx: number, r: number, a0: number, a1: number) {
  const p = (a: number) => [cx + r * Math.sin(a), cx - r * Math.cos(a)]
  const [x0, y0] = p(a0)
  const [x1, y1] = p(a1)
  return `M ${x0} ${y0} A ${r} ${r} 0 ${a1 - a0 > Math.PI ? 1 : 0} 1 ${x1} ${y1}`
}

export function Donut({ slices, size = 160, thickness = 16, center, legend = 'full', ariaLabel }: Props) {
  const [on, setOn] = useState<string | null>(null)
  const navigate = useNavigate()
  const total = slices.reduce((s, x) => s + x.value, 0)
  const r = (size - thickness) / 2
  const cx = size / 2
  // A 2px surface gap between slices, measured on the ring.
  const gap = slices.filter((s) => s.value > 0).length > 1 ? 2.5 / r : 0
  const visible = slices.filter((s) => s.value > 0)
  const starts = visible.map((_, i) => visible.slice(0, i).reduce((acc, x) => acc + (x.value / total) * Math.PI * 2, 0))
  const paths = visible.map((s, i) => {
    const span = (s.value / total) * Math.PI * 2
    const a0 = starts[i] + gap / 2
    const a1 = Math.max(starts[i] + span - gap / 2, a0 + 0.001)
    // A full circle cannot be one arc: split it in two.
    const d = span >= Math.PI * 2 - 1e-6 ? `${arc(cx, r, 0, Math.PI)} ${arc(cx, r, Math.PI, Math.PI * 2 - 1e-4)}` : arc(cx, r, a0, a1)
    return { s, d }
  })
  const hovered = slices.find((s) => s.key === on)
  const headline = hovered ? { value: num(hovered.value), label: `${hovered.label} · ${pct(hovered.value, total)} %` } : center
  return (
    <div className="cm-donut-wrap">
      <svg
        className={`cm-donut${on ? ' has-focus' : ''}`}
        width={size}
        height={size}
        viewBox={`0 0 ${size} ${size}`}
        role="img"
        aria-label={`${ariaLabel}: ${slices.map((s) => `${s.label} ${s.value}`).join(', ')}`}
        style={{ flex: 'none' }}
      >
        <circle cx={cx} cy={cx} r={r} fill="none" stroke="var(--cm-track)" strokeWidth={thickness} />
        {paths.map(({ s, d }) => (
          <path
            key={s.key}
            d={d}
            fill="none"
            stroke={s.color}
            strokeWidth={on === s.key ? thickness + 4 : thickness}
            className={on === s.key ? 'is-on' : undefined}
            style={s.to ? { cursor: 'pointer' } : undefined}
            onClick={s.to ? () => navigate(s.to!) : undefined}
            onMouseEnter={() => setOn(s.key)}
            onMouseLeave={() => setOn(null)}
          >
            <title>{`${s.label}: ${num(s.value)} (${pct(s.value, total)} %)`}</title>
          </path>
        ))}
        {headline && size >= 120 && (
          <>
            <text x={cx} y={cx + 2} textAnchor="middle" style={{ fontSize: size / 6, fontWeight: 680, fill: 'var(--cm-ink)', letterSpacing: '-0.02em' }}>
              {headline.value}
            </text>
            <text x={cx} y={cx + size / 9 + 4} textAnchor="middle" style={{ fontSize: 11.5, fill: 'var(--cm-ink-2)' }}>
              {headline.label.length > 26 ? headline.label.slice(0, 25) + '…' : headline.label}
            </text>
          </>
        )}
      </svg>
      {legend !== 'none' && (
        <ul className={`cm-legend${legend === 'compact' ? ' is-compact' : ''}`}>
          {slices.map((s) => (
            <li key={s.key} className={on === s.key ? 'is-on' : undefined} onMouseEnter={() => setOn(s.key)} onMouseLeave={() => setOn(null)}>
              <i style={{ background: s.color }} />
              {s.to ? (
                <Link to={s.to} title={s.label}>
                  {s.label}
                </Link>
              ) : (
                <span title={s.label}>{s.label}</span>
              )}
              <b>{num(s.value)}</b>
              {legend === 'full' && <em>{pct(s.value, total)} %</em>}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
