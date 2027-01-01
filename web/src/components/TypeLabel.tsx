import { typeColor } from '../palette'

// TypeLabel shows a normalized type with its fixed series color.
export function TypeLabel({ type, label }: { type: string; label: string }) {
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, whiteSpace: 'nowrap' }}>
      <i aria-hidden="true" style={{ width: 9, height: 9, borderRadius: 3, background: typeColor(type), flex: 'none' }} />
      {label}
    </span>
  )
}
