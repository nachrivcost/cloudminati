import { ActionIcon, Button, Group, Pagination, Text, TextInput } from '@mantine/core'
import { IconChevronDown, IconChevronRight } from '@tabler/icons-react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { api, type ChangeEvent, type EventPage, type Resource } from '../api'
import { fmtDate } from '../format'
import { Author } from './Author'
import { messages, num } from '../i18n'

const L = messages(
  {
    title: {
      create: 'Created', delete: 'Deleted', rename: 'Renamed', tags: 'Tags', state: 'Status',
      size: 'Size', version: 'Version', network: 'Network', other: 'Change',
    } as Record<string, string>,
    fieldLabel: {
      ips: 'IPs', fqdns: 'FQDNs', instance_type: 'instance type', instance_class: 'class', subnet_id: 'subnet',
      image_id: 'image', cidr_block: 'CIDR', cidr_blocks: 'CIDR', routes: 'routes', subnet_ids: 'subnets',
      image_uri: 'image', origins: 'origins', bucket_region: 'bucket region',
    } as Record<string, string>,
    baseline: 'Present in the first sync',
    createdAtProvider: (d: string) => `Created at the provider on ${d}`,
    auditOnlyTitle: 'Recorded by the audit log but not seen between two syncs (e.g. it was reverted).',
    auditOnly: 'audit only',
    reconstructed: 'reconstructed · partial data',
    moved: (p: string) => `Account moved to project ${p}`,
    before: (p: string) => `Previously in ${p}`,
    beforeNone: 'Previously without a project',
    system: 'system',
    history: 'History',
    trackingSince: (d: string) => `Changes tracked since ${d} (first sync of the account)`,
    empty: 'No changes since the account has been tracked.',
    emptyRange: 'No changes between these dates.',
    show: 'Show the history',
    hide: 'Hide the history',
    from: 'From',
    to: 'To',
    clear: 'Clear dates',
    newest: 'Newest',
    oldest: 'Oldest',
    pages: 'History pages',
    previousPage: 'Previous page',
    nextPage: 'Next page',
    range: (a: string, b: string, n: string) => `${a}–${b} of ${n}`,
  },
  {
    title: {
      create: 'Creado', delete: 'Eliminado', rename: 'Renombrado', tags: 'Tags', state: 'Estado',
      size: 'Tamaño', version: 'Versión', network: 'Red', other: 'Cambio',
    },
    fieldLabel: {
      ips: 'IPs', fqdns: 'FQDNs', instance_type: 'tipo de instancia', instance_class: 'clase', subnet_id: 'subred',
      image_id: 'imagen', cidr_block: 'CIDR', cidr_blocks: 'CIDR', routes: 'rutas', subnet_ids: 'subredes',
      image_uri: 'imagen', origins: 'orígenes', bucket_region: 'región del bucket',
    },
    baseline: 'Presente en la primera sincronización',
    createdAtProvider: (d) => `Creado en el proveedor el ${d}`,
    auditOnlyTitle: 'Lo registra la auditoría, pero no se vio entre dos sincronizaciones (p. ej. se revirtió).',
    auditOnly: 'solo en auditoría',
    reconstructed: 'reconstruido · datos parciales',
    moved: (p) => `Cuenta movida al proyecto ${p}`,
    before: (p) => `Antes en ${p}`,
    beforeNone: 'Antes sin proyecto',
    system: 'sistema',
    history: 'Histórico',
    trackingSince: (d) => `Seguimiento de cambios desde el ${d} (primera sincronización de la cuenta)`,
    empty: 'Sin cambios desde que se sigue la cuenta.',
    emptyRange: 'Sin cambios entre estas fechas.',
    show: 'Mostrar el histórico',
    hide: 'Ocultar el histórico',
    from: 'Desde',
    to: 'Hasta',
    clear: 'Quitar fechas',
    newest: 'Más reciente',
    oldest: 'Más antiguo',
    pages: 'Páginas del histórico',
    previousPage: 'Página anterior',
    nextPage: 'Página siguiente',
    range: (a, b, n) => `${a}–${b} de ${n}`,
  },
)

function text(v: unknown): string {
  if (v === null || v === undefined || v === '') return '—'
  if (typeof v === 'string') return v
  if (typeof v === 'object' && v !== null && 'raw' in v) return String((v as { raw: unknown }).raw)
  return JSON.stringify(v)
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

// Diff shows what changed: keys for tags, items for lists, before → after for the rest.
function Diff({ e }: { e: ChangeEvent }) {
  const { old_value: o, new_value: n } = e
  if (o === null && n === null) return null
  if (isRecord(o) && isRecord(n) && e.change_kind === 'tags') {
    const keys = [...new Set([...Object.keys(o), ...Object.keys(n)])].sort()
    const items: ReactNode[] = []
    for (const k of keys) {
      if (!(k in o)) items.push(<span key={k} className="cm-chg add">+ {k}={text(n[k])}</span>)
      else if (!(k in n)) items.push(<span key={k} className="cm-chg del">− {k}</span>)
      else if (text(o[k]) !== text(n[k])) items.push(<span key={k} className="cm-chg">{k}: {text(o[k])} → {text(n[k])}</span>)
    }
    return <div className="cm-diff">{items}</div>
  }
  if (Array.isArray(o) || Array.isArray(n)) {
    const before = (Array.isArray(o) ? o : []).map(text)
    const after = (Array.isArray(n) ? n : []).map(text)
    return (
      <div className="cm-diff">
        {after.filter((v) => !before.includes(v)).map((v) => <span key={'+' + v} className="cm-chg add">+ {v}</span>)}
        {before.filter((v) => !after.includes(v)).map((v) => <span key={'-' + v} className="cm-chg del">− {v}</span>)}
      </div>
    )
  }
  return (
    <div className="cm-diff">
      <span className="cm-chg">{text(o)} → {text(n)}</span>
    </div>
  )
}

function EventRow({ e, r }: { e: ChangeEvent; r: Resource }) {
  const t = L()
  if (e.change_kind === 'move') {
    return (
      <>
        <div className="cm-hist-what">
          <strong>{t.moved(text(e.new_value))}</strong>
          <small>{e.old_value ? t.before(text(e.old_value)) : t.beforeNone}</small>
        </div>
        <div className="cm-hist-who"><Author a={{ ...e, author_id: e.author_id ?? t.system }} /></div>
      </>
    )
  }
  const baseline = e.change_kind === 'create' && e.attribution === 'none'
  let head = t.title[e.change_kind] ?? e.change_kind
  if (e.field && (e.change_kind === 'other' || e.change_kind === 'network' || e.change_kind === 'size')) head += ` · ${t.fieldLabel[e.field] ?? e.field}`
  return (
    <>
      <div className="cm-hist-what">
        {baseline ? (
          <>
            <strong>{t.baseline}</strong>
            {r.created_at_provider && <small>{t.createdAtProvider(fmtDate(r.created_at_provider))}</small>}
          </>
        ) : (
          <>
            <strong>{head}</strong>
            {e.source === 'audit' && <span className="cm-pill muted" title={t.auditOnlyTitle}>{t.auditOnly}</span>}
            {e.source === 'reconstructed' && <span className="cm-pill warn">{t.reconstructed}</span>}
            {e.change_kind !== 'create' && e.change_kind !== 'delete' && <Diff e={e} />}
          </>
        )}
      </div>
      <div className="cm-hist-who">{!baseline && <Author a={e} kind={e.change_kind} />}</div>
    </>
  )
}

const PAGE = 10
const storageKey = 'cloudminati.history'

function storedOpen(): boolean {
  try {
    return localStorage.getItem(storageKey) !== 'closed'
  } catch {
    return true
  }
}

// dayStart is the local midnight of a yyyy-mm-dd date, plus some days.
function dayStart(day: string, plus = 0): string {
  const d = new Date(`${day}T00:00:00`)
  d.setDate(d.getDate() + plus)
  return d.toISOString()
}

// History is the resource timeline: its changes and the moves of its account, newest first.
export function History({ r }: { r: Resource }) {
  const t = L()
  const [open, setOpen] = useState(storedOpen)
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [page, setPage] = useState(1)
  const query = new URLSearchParams({ limit: String(PAGE), offset: String((page - 1) * PAGE) })
  if (from) query.set('from', dayStart(from))
  if (to) query.set('to', dayStart(to, 1))
  const { data, error } = useQuery({
    queryKey: ['events', r.id, query.toString()],
    queryFn: () => api.get<EventPage>(`/resources/${r.id}/events?${query}`),
    placeholderData: keepPreviousData,
  })
  const toggle = () => {
    setOpen(!open)
    try {
      localStorage.setItem(storageKey, open ? 'closed' : 'open')
    } catch {
      // Private mode: the choice lasts until the page reloads.
    }
  }
  const total = data?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / PAGE))
  const first = (page - 1) * PAGE
  const ranged = from !== '' || to !== ''
  return (
    <section className="cm-panel">
      <h2 className={open ? 'cm-panel-title cm-hist-title' : 'cm-panel-title cm-hist-title closed'}>
        <Group gap={6} wrap="nowrap">
          <ActionIcon size="sm" variant="subtle" color="gray" onClick={toggle} aria-expanded={open} aria-label={open ? t.hide : t.show}>
            {open ? <IconChevronDown size={16} /> : <IconChevronRight size={16} />}
          </ActionIcon>
          {t.history}{data && ` (${num(total)})`}
        </Group>
        <small>{t.trackingSince(fmtDate(r.tracking_since))}</small>
      </h2>
      {open && (
        <>
          {(ranged || total > PAGE) && (
            <Group gap="xs" mb="sm" align="flex-end">
              <TextInput type="date" size="xs" label={t.from} value={from} max={to || '9999-12-31'}
                onChange={(e) => { setFrom(e.currentTarget.value); setPage(1) }} />
              <TextInput type="date" size="xs" label={t.to} value={to} min={from} max="9999-12-31"
                onChange={(e) => { setTo(e.currentTarget.value); setPage(1) }} />
              {ranged && <Button size="xs" variant="subtle" onClick={() => { setFrom(''); setTo(''); setPage(1) }}>{t.clear}</Button>}
            </Group>
          )}
          {error && <Text c="red" size="sm">{error.message}</Text>}
          {data && data.events.length === 0 && <p className="cm-empty">{ranged ? t.emptyRange : t.empty}</p>}
          {data && data.events.length > 0 && (
            <ol className="cm-hist">
              {data.events.map((e) => (
                <li key={`${e.change_kind}-${e.id}`}>
                  <time className="cm-hist-when" dateTime={e.occurred_at}>{fmtDate(e.occurred_at)}</time>
                  <EventRow e={e} r={r} />
                </li>
              ))}
            </ol>
          )}
          {pages > 1 && (
            <Group component="nav" aria-label={t.pages} justify="space-between" mt="sm">
              <Text size="xs" c="dimmed">{t.range(num(first + 1), num(Math.min(first + PAGE, total)), num(total))}</Text>
              <Group gap="xs">
                <Button size="compact-xs" variant="default" disabled={page === 1} onClick={() => setPage(1)}>{t.newest}</Button>
                <Pagination size="xs" total={pages} value={page} onChange={setPage}
                  getControlProps={(c) => ({ 'aria-label': c === 'previous' ? t.previousPage : t.nextPage })} />
                <Button size="compact-xs" variant="default" disabled={page === pages} onClick={() => setPage(pages)}>{t.oldest}</Button>
              </Group>
            </Group>
          )}
        </>
      )}
    </section>
  )
}
