import { Anchor, Group } from '@mantine/core'
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import type { ScopeRef } from '../api'
import { messages } from '../i18n'
import { scopeLink } from '../scope'

const L = messages({ breadcrumb: 'Scale', global: 'Global' }, { breadcrumb: 'Escala', global: 'Global' })

type Props = { path?: ScopeRef[]; title: ReactNode; subtitle?: ReactNode; actions?: ReactNode }

// PageHeader is the scale breadcrumb, the title and the page actions.
export function PageHeader({ path, title, subtitle, actions }: Props) {
  const t = L()
  const crumbs = path && path.length > 0 ? path.slice(0, -1) : undefined
  return (
    <Group justify="space-between" align="flex-end" gap="md" wrap="wrap">
      <div style={{ minWidth: 0 }}>
        {crumbs && (
          <nav aria-label={t.breadcrumb} style={{ fontSize: 13, color: 'var(--cm-ink-3)', marginBottom: 4 }}>
            <Anchor component={Link} to="/" c="var(--cm-ink-2)" size="sm">
              {t.global}
            </Anchor>
            {crumbs.map((c) => (
              <span key={`${c.scope}-${c.id}`}>
                {' › '}
                <Anchor component={Link} to={scopeLink(c)} c="var(--cm-ink-2)" size="sm">
                  {c.name}
                </Anchor>
              </span>
            ))}
            {' › '}
            <span aria-current="page" style={{ color: 'var(--cm-ink)', fontWeight: 550 }}>
              {path![path!.length - 1]?.name}
            </span>
          </nav>
        )}
        <h1 style={{ fontSize: 26, fontWeight: 680, letterSpacing: '-0.02em', margin: 0, lineHeight: 1.2 }}>{title}</h1>
        {subtitle && <div style={{ color: 'var(--cm-ink-2)', marginTop: 4, fontSize: 14 }}>{subtitle}</div>}
      </div>
      {actions && <Group gap="xs">{actions}</Group>}
    </Group>
  )
}
