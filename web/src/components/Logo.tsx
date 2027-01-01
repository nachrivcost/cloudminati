// The cloud that watches: one stroke, recolored per theme through currentColor.
export function LogoMark({ size = 28 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 64 64" aria-hidden="true" style={{ flex: 'none', color: 'var(--cm-link)' }}>
      <path
        d="M18 46 a11 11 0 0 1 -1.5 -21.9 A15.5 15.5 0 0 1 46.5 21 A12.5 12.5 0 0 1 47 46 Z"
        fill="none"
        stroke="currentColor"
        strokeWidth="5.5"
        strokeLinejoin="round"
      />
      <path d="M17 35 Q32 22 47 35 Q32 48 17 35 Z" fill="currentColor" />
      <circle cx="32" cy="35" r="5" fill="var(--cm-panel)" />
    </svg>
  )
}

export function Logo() {
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 10, fontWeight: 680, fontSize: 16, letterSpacing: '-0.01em', color: 'var(--cm-ink)' }}>
      <LogoMark />
      Cloudminati
    </span>
  )
}
