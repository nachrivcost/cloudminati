import { Anchor, Stack } from '@mantine/core'
import { IconAlertTriangle } from '@tabler/icons-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import type { Attribution, Overview as Data, OverviewChild } from '../api'
import { ago, changeLabel, fmtDate, productLabel, providerAccounts, providerLabel, statusLabel, typePlural } from '../format'
import { OTHER, language, providerColor, typeColor } from '../palette'
import { authorText } from '../author'
import { Donut, type Slice } from './Donut'
import { scopeLink } from '../scope'
import { messages, num } from '../i18n'

const L = messages(
  {
    other: (list: string) => `Other (${list})`,
    clients: 'Clients',
    projects: 'Projects',
    accounts: 'Accounts',
    resources: 'Resources',
    machines: 'Machines',
    k8s: 'K8s clusters',
    functions: 'Functions',
    databases: 'Databases',
    withProblems: 'With problems',
    unassigned: 'Unassigned',
    inventoryByType: 'Inventory by type',
    nResources: (v: string) => `${v} resources`,
    noResources: 'No resources inventoried yet. They will appear after the first sync of the accounts.',
    resourcesLower: 'resources',
    resourcesByType: 'Resources by type',
    noAccess: 'no access',
    outOfOrg: 'outside the organization',
    lastSync: (s: string) => `last sync ${s}`,
    upToDate: 'up to date',
    withProblemsLower: 'with problems',
    neverSynced: 'not synced yet',
    disabled: 'disabled',
    noAccounts: 'No accounts',
    accountsUpToDate: (ok: string, total: string) => `${ok} of ${total} accounts up to date`,
    oldestSync: (a: string) => `Oldest sync ${a}`,
    dataFrom: (a: string) => `data from ${a}`,
    noDataYet: 'no data yet',
    andMore: (k: number) => `and ${k} more`,
    oldestData: 'Oldest data',
    project: (k: number): string => (k === 1 ? 'project' : 'projects'),
    account: (k: number): string => (k === 1 ? 'account' : 'accounts'),
    accountAndSync: 'Account and sync',
    provider: 'Provider',
    regions: 'Regions',
    status: 'Status',
    lastSyncTitle: 'Last sync',
    nextSync: 'Next sync',
    providersAndSync: 'Providers and sync',
    resourcesByProvider: 'Resources by provider',
    noLinkedAccounts: 'No linked accounts.',
    versions: 'Versions',
    noManagedVersions: 'No managed service versions.',
    moreVersions: (k: number) => `+${k} versions`,
    functionsByLanguage: 'Functions by language',
    noRuntimes: 'No functions with a known runtime.',
    expired: 'Expired',
    expiring: 'Expiring soon',
    weak: 'Weak',
    certificates: 'Certificates',
    noCertificates: 'No certificates from the provider or from agents.',
    cryptography: 'Cryptography',
    keys: 'KMS keys',
    quantumVulnerable: 'Quantum-vulnerable keys',
    tlsEndpoints: 'TLS endpoints',
    tlsWeak: 'Weak by the TLS policy',
    noPQ: 'Without post-quantum key exchange',
    noCrypto: 'No KMS keys or TLS listeners.',
    cbom: 'Download CBOM',
    cbomHint: 'CycloneDX 1.7 with every key, TLS policy and certificate of this scope',
    noResourcesLower: 'no resources',
    lastSyncFailed: 'last sync failed',
    noAccountsLower: 'no accounts',
    noClients: 'No clients yet.',
    noProjects: 'This client has no projects yet.',
    noProjectAccounts: 'This project has no linked accounts yet.',
    client: 'Client',
    projectCol: 'Project',
    accountCol: 'Account',
    composition: 'Composition',
    oldestSyncCol: 'Oldest sync',
    by: (name: string) => `by ${name}`,
    recentChanges: 'Recent changes',
    trackingSince: (d: string) => `tracking since ${d}`,
    noChanges: 'No changes detected. New resources are not listed here.',
  },
  {
    other: (list) => `Otros (${list})`,
    clients: 'Clientes',
    projects: 'Proyectos',
    accounts: 'Cuentas',
    resources: 'Recursos',
    machines: 'Máquinas',
    k8s: 'Clusters K8s',
    functions: 'Funciones',
    databases: 'Bases de datos',
    withProblems: 'Con problemas',
    unassigned: 'Por asignar',
    inventoryByType: 'Inventario por tipo',
    nResources: (v) => `${v} recursos`,
    noResources: 'Sin recursos inventariados todavía. Aparecerán tras la primera sincronización de las cuentas.',
    resourcesLower: 'recursos',
    resourcesByType: 'Recursos por tipo',
    noAccess: 'sin acceso',
    outOfOrg: 'fuera de la organización',
    lastSync: (s) => `última sync ${s}`,
    upToDate: 'al día',
    withProblemsLower: 'con problemas',
    neverSynced: 'sin sincronizar aún',
    disabled: 'desactivadas',
    noAccounts: 'Sin cuentas',
    accountsUpToDate: (ok, total) => `${ok} de ${total} cuentas al día`,
    oldestSync: (a) => `Sync más antigua ${a}`,
    dataFrom: (a) => `datos de ${a}`,
    noDataYet: 'sin datos todavía',
    andMore: (k) => `y ${k} más`,
    oldestData: 'Datos más antiguos',
    project: (k) => (k === 1 ? 'proyecto' : 'proyectos'),
    account: (k) => (k === 1 ? 'cuenta' : 'cuentas'),
    accountAndSync: 'Cuenta y sync',
    provider: 'Proveedor',
    regions: 'Regiones',
    status: 'Estado',
    lastSyncTitle: 'Última sync',
    nextSync: 'Próxima sync',
    providersAndSync: 'Proveedores y sync',
    resourcesByProvider: 'Recursos por proveedor',
    noLinkedAccounts: 'Sin cuentas vinculadas.',
    versions: 'Versiones',
    noManagedVersions: 'Sin versiones de servicios gestionados.',
    moreVersions: (k) => `+${k} versiones`,
    functionsByLanguage: 'Funciones por lenguaje',
    noRuntimes: 'Sin funciones con runtime conocido.',
    expired: 'Caducados',
    expiring: 'Caducan pronto',
    weak: 'Débiles',
    certificates: 'Certificados',
    noCertificates: 'Sin certificados del proveedor ni de agentes.',
    cryptography: 'Criptografía',
    keys: 'Claves de KMS',
    quantumVulnerable: 'Claves vulnerables a la computación cuántica',
    tlsEndpoints: 'Endpoints TLS',
    tlsWeak: 'Débiles según la política TLS',
    noPQ: 'Sin intercambio de claves poscuántico',
    noCrypto: 'Sin claves de KMS ni listeners TLS.',
    cbom: 'Descargar CBOM',
    cbomHint: 'CycloneDX 1.7 con todas las claves, políticas TLS y certificados de este ámbito',
    noResourcesLower: 'sin recursos',
    lastSyncFailed: 'última sync con error',
    noAccountsLower: 'sin cuentas',
    noClients: 'Sin clientes todavía.',
    noProjects: 'Este cliente aún no tiene proyectos.',
    noProjectAccounts: 'Este proyecto aún no tiene cuentas vinculadas.',
    client: 'Cliente',
    projectCol: 'Proyecto',
    accountCol: 'Cuenta',
    composition: 'Composición',
    oldestSyncCol: 'Sync más antigua',
    by: (name) => `por ${name}`,
    recentChanges: 'Cambios recientes',
    trackingSince: (d) => `seguimiento desde el ${d}`,
    noChanges: 'Sin cambios detectados. Las altas de recursos no aparecen aquí.',
  },
)

const MAX_TYPE_SLICES = 7
const n = (v: number) => num(v)
const quote = (s: string) => (/\s/.test(s) ? `"${s}"` : s)

// searchScope is the search filter that reproduces the overview's scope.
function searchScope(d: Data) {
  const client = d.path.find((p) => p.scope === 'client')
  const project = d.path.find((p) => p.scope === 'project')
  return [client && `client:${quote(client.name)}`, project && `project:${quote(project.name)}`, d.account && `account:${d.account.external_id}`]
    .filter(Boolean)
    .join(' ')
}

// accountsLink opens the account list with the overview's scope.
function accountsLink(d: Data, filters: Record<string, string>) {
  const q = new URLSearchParams(filters)
  const client = d.path.find((p) => p.scope === 'client')
  const project = d.path.find((p) => p.scope === 'project')
  if (project) q.set('project_id', String(project.id))
  else if (client) q.set('client_id', String(client.id))
  return `/accounts?${q}`
}

// certsLink opens the certificate list filtered by status within the overview's scope; it counts
// with the same rules as the overview's figures.
function certsLink(d: Data, status: string) {
  const q = new URLSearchParams(status ? { status } : {})
  const client = d.path.find((p) => p.scope === 'client')
  const project = d.path.find((p) => p.scope === 'project')
  if (d.account) q.set('account_id', String(d.account.id))
  else if (project) q.set('project_id', String(project.id))
  else if (client) q.set('client_id', String(client.id))
  return `/certificates?${q}`
}

// searchLink opens the search for filters within the overview's scope.
const searchLink = (d: Data, filters: string) => `/search?q=${encodeURIComponent(`${filters} ${searchScope(d)}`.trim())}`
const types = (ts: string[]) => ts.map((t) => `type:${t}`).join(' ')

function typeSlices(d: Data): Slice[] {
  const m = L()
  const named = d.types.filter((t) => typeColor(t.type) !== OTHER).slice(0, MAX_TYPE_SLICES)
  const rest = d.types.filter((t) => !named.includes(t))
  const slices: Slice[] = named.map((t) => ({ key: t.type, label: typePlural(t.type), value: t.count, color: typeColor(t.type), to: searchLink(d, types([t.type])) }))
  const other = rest.reduce((s, t) => s + t.count, 0)
  if (other > 0)
    slices.push({
      key: 'other',
      label: m.other(rest.map((x) => typePlural(x.type)).join(', ')),
      value: other,
      color: OTHER,
      to: searchLink(d, types(rest.map((t) => t.type))),
    })
  return slices
}

function Facts({ d }: { d: Data }) {
  const count = (t: string) => d.types.find((x) => x.type === t)?.count ?? 0
  const search = (t: string) => searchLink(d, types([t]))
  const byProvider = (p: string) => d.providers.find((x) => x.provider === p)?.accounts ?? 0
  const providers = Array.from(new Set(['aws', 'gcp', ...d.providers.map((p) => p.provider)]))
  const t = L()
  const items: { label: string; value: number; to?: string; bad?: boolean }[] = []
  if (d.scope === 'global') items.push({ label: t.clients, value: d.clients, to: '/clients' })
  if (d.scope === 'client') items.push({ label: t.projects, value: d.projects })
  if (d.scope !== 'account') for (const p of providers) if (p === 'aws' || p === 'gcp' || byProvider(p) > 0) items.push({ label: providerAccounts(p), value: byProvider(p), to: accountsLink(d, { provider: p }) })
  items.push({ label: t.resources, value: d.resources, to: searchLink(d, '*') })
  items.push({ label: t.machines, value: count('vm'), to: search('vm') })
  items.push({ label: t.k8s, value: count('k8s_cluster'), to: search('k8s_cluster') })
  items.push({ label: t.functions, value: count('serverless_function'), to: search('serverless_function') })
  if (d.scope === 'account') items.push({ label: t.databases, value: count('managed_db'), to: search('managed_db') })
  if (d.scope !== 'account') items.push({ label: t.withProblems, value: d.health.problems, bad: d.health.problems > 0, to: accountsLink(d, { problems: 'true' }) })
  if (d.scope === 'global' && d.pending_accounts > 0) items.push({ label: t.unassigned, value: d.pending_accounts, to: '/pending' })
  return (
    <div className="cm-facts">
      {items.map((it) => {
        const body = (
          <>
            <small>{it.label}</small>
            <b>{n(it.value)}</b>
          </>
        )
        const cls = it.bad ? 'is-bad' : undefined
        return it.to ? (
          <Link key={it.label} to={it.to} className={cls}>
            {body}
          </Link>
        ) : (
          <div key={it.label} className={cls}>
            {body}
          </div>
        )
      })}
    </div>
  )
}

function Panel({ title, aside, children }: { title: string; aside?: ReactNode; children: ReactNode }) {
  return (
    <section className="cm-panel">
      <h2 className="cm-panel-title">
        {title}
        {aside !== undefined && <small>{aside}</small>}
      </h2>
      {children}
    </section>
  )
}

function Inventory({ d }: { d: Data }) {
  const t = L()
  return (
    <Panel title={t.inventoryByType} aside={t.nResources(n(d.resources))}>
      {d.resources === 0 ? (
        <p className="cm-empty">{t.noResources}</p>
      ) : (
        <Donut slices={typeSlices(d)} center={{ value: n(d.resources), label: t.resourcesLower }} ariaLabel={t.resourcesByType} />
      )}
    </Panel>
  )
}

function syncState(status: string, last: string | null) {
  const t = L()
  if (status === 'no_access') return t.noAccess
  if (status === 'removed_from_org') return t.outOfOrg
  return last ? t.lastSync(statusLabel(last)) : statusLabel(status)
}

function Health({ d }: { d: Data }) {
  const t = L()
  const h = d.health
  const tracked = h.ok + h.problems + h.never_synced
  const parts = [
    { v: h.ok, c: 'var(--cm-ok)', l: t.upToDate },
    { v: h.problems, c: 'var(--cm-bad)', l: t.withProblemsLower },
    { v: h.never_synced, c: 'var(--cm-other)', l: t.neverSynced },
  ].filter((p) => p.v > 0)
  return (
    <div>
      <div style={{ fontWeight: 600 }}>{tracked === 0 ? t.noAccounts : t.accountsUpToDate(n(h.ok), n(tracked))}</div>
      {h.oldest_sync_at && <small style={{ color: 'var(--cm-ink-3)', display: 'block' }}>{t.oldestSync(ago(h.oldest_sync_at))}</small>}
      {tracked > 0 && (
        <div className="cm-bar" style={{ width: '100%', marginTop: 8 }} role="img" aria-label={parts.map((p) => `${p.v} ${p.l}`).join(', ')}>
          {parts.map((p) => (
            <i key={p.l} style={{ flex: p.v, background: p.c }} />
          ))}
        </div>
      )}
      <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 8 }}>
        {h.problems > 0 && <span className="cm-pill bad">{n(h.problems)} {t.withProblemsLower}</span>}
        {h.never_synced > 0 && <span className="cm-pill muted">{n(h.never_synced)} {t.neverSynced}</span>}
        {h.disabled > 0 && <span className="cm-pill muted">{n(h.disabled)} {t.disabled}</span>}
      </div>
      {h.problem_accounts.slice(0, 3).map((p) => (
        <div key={p.account.id} className="cm-alert" role="status">
          <IconAlertTriangle size={16} style={{ flex: 'none', marginTop: 2 }} />
          <div style={{ minWidth: 0 }}>
            <Anchor component={Link} to={scopeLink(p.account)} fw={600} c="var(--cm-bad)" size="sm">
              {p.account.name}
            </Anchor>{' '}
            {syncState(p.status, p.last_sync_status)}
            <small>
              {d.scope === 'global' ? `${p.client} › ${p.project} · ` : ''}
              {p.last_sync_at ? t.dataFrom(ago(p.last_sync_at)) : t.noDataYet}
            </small>
          </div>
        </div>
      ))}
      {h.problem_accounts.length > 3 && <small style={{ color: 'var(--cm-ink-3)' }}>{t.andMore(h.problem_accounts.length - 3)}</small>}
      {h.oldest_accounts.length > 0 && (
        <div style={{ marginTop: 16 }}>
          <h3 className="cm-panel-title" style={{ marginBottom: 6, fontSize: 13 }}>
            {t.oldestData}
          </h3>
          {h.oldest_accounts.map((p) => (
            <div key={p.account.id} className="cm-list-row">
              <div style={{ minWidth: 0 }}>
                <Anchor component={Link} to={scopeLink(p.account)} c="var(--cm-ink)" size="sm" fw={550}>
                  {p.account.name}
                </Anchor>
                {d.scope !== 'project' && <small>{d.scope === 'global' ? `${p.client} › ${p.project}` : p.project}</small>}
              </div>
              <span style={{ whiteSpace: 'nowrap', color: 'var(--cm-ink-2)' }}>{ago(p.last_sync_at)}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

function ProvidersAndSync({ d }: { d: Data }) {
  const t = L()
  const slices = d.providers.map((p) => ({
    key: p.provider,
    label: `${providerLabel(p.provider)} · ${n(p.accounts)} ${p.provider === 'gcp' ? t.project(p.accounts) : t.account(p.accounts)}`,
    value: p.resources,
    color: providerColor(p.provider),
    to: searchLink(d, `provider:${p.provider}`),
  }))
  if (d.scope === 'account' && d.account) {
    const acc = d.account
    return (
      <Panel title={t.accountAndSync}>
        <Stack gap={0}>
          <div className="cm-list-row">
            <span>{t.provider}</span>
            <b>{providerLabel(acc.provider)}</b>
          </div>
          <div className="cm-list-row" style={{ alignItems: 'flex-start' }}>
            <span>{t.regions}</span>
            <span style={{ textAlign: 'right' }}>{acc.enabled_regions.join(', ') || '—'}</span>
          </div>
          <div className="cm-list-row">
            <span>{t.status}</span>
            <span className={`cm-pill ${acc.status === 'active' ? 'ok' : acc.status === 'no_access' ? 'bad' : 'muted'}`}>{statusLabel(acc.status)}</span>
          </div>
          <div className="cm-list-row">
            <span>{t.lastSyncTitle}</span>
            <span>
              {ago(acc.last_sync_at)}
              {acc.last_sync_status && acc.last_sync_status !== 'completed' && (
                <span className={`cm-pill ${acc.last_sync_status === 'partial' ? 'warn' : 'bad'}`} style={{ marginLeft: 6 }}>
                  {statusLabel(acc.last_sync_status)}
                </span>
              )}
            </span>
          </div>
          <div className="cm-list-row">
            <span>{t.nextSync}</span>
            <span>{fmtDate(acc.next_sync_at)}</span>
          </div>
        </Stack>
      </Panel>
    )
  }
  return (
    <Panel title={t.providersAndSync}>
      <Stack gap="md">
        {slices.length > 1 ? (
          <Donut slices={slices} size={84} thickness={11} legend="compact" ariaLabel={t.resourcesByProvider} />
        ) : slices.length === 1 ? (
          <div className="cm-list-row" style={{ padding: 0 }}>
            <span>{slices[0].label}</span>
            <Link to={slices[0].to!} className="cm-link">
              <b>{t.nResources(n(slices[0].value))}</b>
            </Link>
          </div>
        ) : (
          <p className="cm-empty">{t.noLinkedAccounts}</p>
        )}
        <Health d={d} />
      </Stack>
    </Panel>
  )
}

// Function runtimes go to the language donut, not to the managed products.
const isRuntime = (v: { type: string }) => v.type === 'serverless_function'

function Versions({ d }: { d: Data }) {
  const t = L()
  const products = new Map<string, { key: string; label: string; type: string; product: string; total: number; versions: { v: string; n: number }[] }>()
  for (const v of d.versions.filter((x) => !isRuntime(x))) {
    const key = `${v.type}/${v.product}`
    const cur = products.get(key) ?? { key, label: v.product ? productLabel(v.product) : typePlural(v.type), type: v.type, product: v.product, total: 0, versions: [] }
    cur.total += v.count
    cur.versions.push({ v: v.version, n: v.count })
    products.set(key, cur)
  }
  const managed = [...products.values()].sort((a, b) => b.total - a.total).slice(0, 5)
  const lambdas = d.versions.filter(isRuntime)
  const langs = new Map<string, Slice & { runtimes: string[] }>()
  for (const v of lambdas) {
    const l = language(v.version)
    const cur = langs.get(l.key) ?? { key: l.key, label: l.label, value: 0, color: l.color, runtimes: [] }
    cur.value += v.count
    cur.runtimes.push(v.version)
    langs.set(l.key, cur)
  }
  const langSlices = [...langs.values()]
    .sort((a, b) => b.value - a.value)
    .map((s) => ({ ...s, label: `${s.label} (${s.runtimes.join(', ')})`, to: searchLink(d, s.runtimes.map((r) => `version:${quote(r)}`).join(' ')) }))
  const productFilter = (p: { type: string; product: string }) => [`type:${p.type}`, p.product && `product:${quote(p.product)}`].filter(Boolean).join(' ')
  // Without a product the row is told apart from function runtimes only by its versions.
  const rowFilter = (p: { type: string; product: string; versions: { v: string }[] }) =>
    p.product ? productFilter(p) : `${productFilter(p)} ${p.versions.map((x) => `version:${quote(x.v)}`).join(' ')}`
  return (
    <Panel title={t.versions}>
      <Stack gap="md">
        <div>
          {managed.length === 0 ? (
            <p className="cm-empty">{t.noManagedVersions}</p>
          ) : (
            managed.map((p) => (
              <div key={p.key} className="cm-list-row" style={{ alignItems: 'flex-start' }}>
                <div style={{ minWidth: 0 }}>
                  <Link to={searchLink(d, rowFilter(p))} className="cm-link" style={{ fontWeight: 550 }}>
                    {p.label}
                  </Link>
                  <small>
                    {p.versions.slice(0, 4).map((x, i) => (
                      <span key={x.v}>
                        {i > 0 ? ' · ' : ''}
                        <Link to={searchLink(d, `${productFilter(p)} version:${quote(x.v)}`)} className="cm-link" style={{ whiteSpace: 'nowrap' }}>
                          {x.v} ({n(x.n)})
                        </Link>
                      </span>
                    ))}
                    {p.versions.length > 4 && <> · <span style={{ whiteSpace: 'nowrap' }}>{t.moreVersions(p.versions.length - 4)}</span></>}
                  </small>
                </div>
                <Link to={searchLink(d, rowFilter(p))} className="cm-link">
                  <b>{n(p.total)}</b>
                </Link>
              </div>
            ))
          )}
        </div>
        <div>
          <h3 className="cm-panel-title" style={{ marginBottom: 8 }}>
            {t.functionsByLanguage}
            <small>
              <Link to={searchLink(d, langSlices.flatMap((s) => s.runtimes.map((r) => `version:${quote(r)}`)).join(' '))} className="cm-link">
                {n(langSlices.reduce((s, x) => s + x.value, 0))}
              </Link>
            </small>
          </h3>
          {langSlices.length > 0 ? (
            <Donut slices={langSlices} size={76} thickness={10} legend="compact" ariaLabel={t.functionsByLanguage} />
          ) : (
            <p className="cm-empty">{t.noRuntimes}</p>
          )}
        </div>
        <Certificates d={d} />
        <Crypto d={d} />
      </Stack>
    </Panel>
  )
}

function Certificates({ d }: { d: Data }) {
  const t = L()
  const c = d.certificates
  if (!c) return null
  const rows = [
    { label: t.expired, value: c.expired, status: 'expired' },
    { label: t.expiring, value: c.expiring, status: 'expiring' },
    { label: t.weak, value: c.weak, status: 'weak' },
  ]
  return (
    <div>
      <h3 className="cm-panel-title" style={{ marginBottom: 4 }}>
        {t.certificates}
        <small>
          <Link to={certsLink(d, '')} className="cm-link">{n(c.total)}</Link>
        </small>
      </h3>
      {c.total === 0 ? (
        <p className="cm-empty">{t.noCertificates}</p>
      ) : (
        rows.map((r) => (
          <div key={r.status} className="cm-list-row">
            <span>{r.label}</span>
            <Link to={certsLink(d, r.status)} className="cm-link" style={r.value > 0 ? { color: 'var(--cm-bad)' } : undefined}>
              <b>{n(r.value)}</b>
            </Link>
          </div>
        ))
      )}
    </div>
  )
}

// cbomLink downloads the CBOM of the overview's scope.
function cbomLink(d: Data) {
  const q = new URLSearchParams()
  const client = d.path.find((p) => p.scope === 'client')
  const project = d.path.find((p) => p.scope === 'project')
  if (d.account) q.set('account_id', String(d.account.id))
  else if (project) q.set('project_id', String(project.id))
  else if (client) q.set('client_id', String(client.id))
  const s = q.toString()
  return `/api/cbom${s ? `?${s}` : ''}`
}

function Crypto({ d }: { d: Data }) {
  const t = L()
  const c = d.crypto
  if (!c) return null
  const rows = [
    { label: t.quantumVulnerable, value: c.quantum_vulnerable, q: 'key:quantum-vulnerable', bad: true },
    { label: t.tlsEndpoints, value: c.tls_resources, q: 'tls:*', bad: false },
    { label: t.tlsWeak, value: c.weak, q: 'tls:weak', bad: true },
    { label: t.noPQ, value: c.no_pq, q: 'tls:no-pq', bad: true },
  ]
  return (
    <div>
      <h3 className="cm-panel-title" style={{ marginBottom: 4 }}>
        {t.cryptography}
        <small>
          <a href={cbomLink(d)} download className="cm-link" title={t.cbomHint}>{t.cbom}</a>
        </small>
      </h3>
      {c.keys + c.tls_resources === 0 ? (
        <p className="cm-empty">{t.noCrypto}</p>
      ) : (
        <>
          <div className="cm-list-row">
            <span>{t.keys}</span>
            <Link to={searchLink(d, 'key:*')} className="cm-link"><b>{n(c.keys)}</b></Link>
          </div>
          {rows.map((r) => (
            <div key={r.q} className="cm-list-row">
              <span>{r.label}</span>
              <Link to={searchLink(d, r.q)} className="cm-link" style={r.bad && r.value > 0 ? { color: 'var(--cm-bad)' } : undefined}>
                <b>{n(r.value)}</b>
              </Link>
            </div>
          ))}
        </>
      )}
    </div>
  )
}

function Composition({ types }: { types: Record<string, number> }) {
  const entries = Object.entries(types).sort((a, b) => b[1] - a[1])
  const label = entries.map(([t, v]) => `${typePlural(t)}: ${v}`).join(', ')
  return (
    <div className="cm-bar" role="img" aria-label={label || L().noResourcesLower} title={label}>
      {entries.map(([t, v]) => (
        <i key={t} style={{ flex: v, background: typeColor(t) }} />
      ))}
    </div>
  )
}

function ChildState({ c, kind }: { c: OverviewChild; kind: string }) {
  const t = L()
  if (kind === 'account') {
    const cls = c.problems > 0 ? 'bad' : c.status === 'active' ? 'ok' : 'muted'
    return <span className={`cm-pill ${cls}`}>{c.problems > 0 && c.status === 'active' ? t.lastSyncFailed : statusLabel(c.status ?? '')}</span>
  }
  if (c.accounts === 0) return <span className="cm-pill muted">{t.noAccountsLower}</span>
  return (
    <span style={{ display: 'inline-flex', gap: 4, flexWrap: 'wrap' }}>
      {c.accounts - c.problems > 0 && <span className="cm-pill ok">{n(c.accounts - c.problems)} {t.upToDate}</span>}
      {c.problems > 0 && <span className="cm-pill bad">{n(c.problems)} {t.withProblemsLower}</span>}
    </span>
  )
}

function Children({ d }: { d: Data }) {
  const t = L()
  const kind = d.child_kind
  if (!kind) return null
  const childTitle = { client: t.clients, project: t.projects, account: t.accounts }
  const linkTo = (c: OverviewChild) => scopeLink({ scope: kind, id: c.id })
  return (
    <Panel title={childTitle[kind]} aside={n(d.children.length)}>
      {d.children.length === 0 ? (
        <p className="cm-empty">{kind === 'client' ? t.noClients : kind === 'project' ? t.noProjects : t.noProjectAccounts}</p>
      ) : (
        <div className="cm-table-wrap">
          <table className="cm-table">
            <thead>
              <tr>
                <th>{kind === 'client' ? t.client : kind === 'project' ? t.projectCol : t.accountCol}</th>
                {kind === 'account' && <th>{t.provider}</th>}
                <th>{t.status}</th>
                <th className="cm-hide-narrow">{t.composition}</th>
                <th className="num">{t.resources}</th>
                <th className="cm-hide-narrow">{kind === 'account' ? t.lastSyncTitle : t.oldestSyncCol}</th>
              </tr>
            </thead>
            <tbody>
              {d.children.map((c) => (
                <tr key={c.id}>
                  <td>
                    <Anchor component={Link} to={linkTo(c)} fw={600} c="var(--cm-ink)">
                      {c.name}
                    </Anchor>
                    <small>{kind === 'account' ? c.external_id : `${n(c.accounts)} ${t.account(c.accounts)}`}</small>
                  </td>
                  {kind === 'account' && <td>{providerLabel(c.provider ?? '')}</td>}
                  <td>
                    <ChildState c={c} kind={kind} />
                  </td>
                  <td className="cm-hide-narrow">
                    <Composition types={c.types} />
                  </td>
                  <td className="num">
                    <b>{n(c.resources)}</b>
                  </td>
                  <td className="cm-hide-narrow" style={{ whiteSpace: 'nowrap' }}>{c.oldest_sync_at ? ago(c.oldest_sync_at) : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  )
}

function authorLine(c: Attribution) {
  const a = authorText(c)
  return c.author_type === 'unknown' || !c.author_type ? a.name : L().by(a.name)
}

const changeColor: Record<string, string> = { delete: 'var(--cm-bad)', state: 'var(--cm-warn)', version: 'var(--cm-s7)' }

function Changes({ d }: { d: Data }) {
  const t = L()
  return (
    <Panel title={t.recentChanges} aside={d.tracking_since ? t.trackingSince(fmtDate(d.tracking_since)) : undefined}>
      {d.changes.length === 0 ? (
        <p className="cm-empty">{t.noChanges}</p>
      ) : (
        d.changes.map((c) => (
          <div key={c.id} className="cm-list-row" style={{ justifyContent: 'flex-start', alignItems: 'flex-start' }}>
            <i style={{ width: 8, height: 8, borderRadius: '50%', marginTop: 7, flex: 'none', background: changeColor[c.change_kind] ?? 'var(--cm-ink-3)' }} />
            <div style={{ minWidth: 0 }}>
              <Anchor component={Link} to={`/resources/${c.resource_id}`} c="var(--cm-ink)" size="sm" fw={550}>
                {c.resource_name}
              </Anchor>{' '}
              <span style={{ color: 'var(--cm-ink-2)' }}>
                {changeLabel(c.change_kind)}
                {c.field && c.change_kind === 'other' ? ` (${c.field})` : ''}
              </span>
              <small>
                {c.account.name} · {ago(c.occurred_at)} · {authorLine(c)}
              </small>
            </div>
          </div>
        ))
      )}
    </Panel>
  )
}

// Overview is the summary of one scale of the inventory: global, client, project or account.
export function Overview({ d }: { d: Data }) {
  return (
    <Stack gap="md">
      <Facts d={d} />
      <div className="cm-grid-3">
        <Inventory d={d} />
        <ProvidersAndSync d={d} />
        <Versions d={d} />
      </div>
      {d.child_kind ? (
        <div className="cm-grid-main">
          <Children d={d} />
          <Changes d={d} />
        </div>
      ) : (
        <Changes d={d} />
      )}
    </Stack>
  )
}
