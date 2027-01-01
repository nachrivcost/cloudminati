import type { Attribution } from '../api'
import { authorText } from '../author'

export function Author({ a, kind }: { a: Attribution; kind?: string }) {
  const t = authorText(a, kind)
  const muted = !a.author_type || a.author_type === 'unknown'
  return (
    <span style={{ display: 'block', minWidth: 0 }}>
      <span style={{ fontWeight: muted ? 400 : 550, color: muted ? 'var(--cm-ink-2)' : 'var(--cm-ink)', wordBreak: 'break-all' }}>{t.name}</span>
      {t.detail && <small style={{ display: 'block', color: 'var(--cm-ink-3)', wordBreak: 'break-all' }}>{t.detail}</small>}
    </span>
  )
}
