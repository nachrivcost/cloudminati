import {
  Alert, Anchor, Badge, Button, Group, SegmentedControl, Stack, Table, Text, TextInput, Title,
} from '@mantine/core'
import { IconSearch, IconTrash } from '@tabler/icons-react'
import { useEffect, useState, type FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router'
import { api, type SearchElement, type SearchExplain, type SearchGroup, type SearchPage as Page, type SearchResult, type SoftwareMatch, type CertMatch, type CryptoMatch } from '../api'
import { certName, certStatusColor, certStatusLabel, expiryText, keyLabel } from '../certs'
import { algorithmLabel, cryptoText, protocolsLabel } from '../crypto'
import { TLSBadges } from '../components/ResourceCrypto'
import { errorMessage } from '../components/errors'
import { TypeLabel } from '../components/TypeLabel'
import { fmtDate, providerLabel, typeSingular } from '../format'
import { messages, num } from '../i18n'
import { inventoryStatusColor, inventoryStatusLabel, origin, shortImage } from '../inventory'

const examples = ['10.0.3.15', '10.0.0.0/16', '*.rds.amazonaws.com', 'web-prod', 'type:vm region:eu-west-1', 'tag:env=prod', 'php 7.4', 'software:openssl', 'cert:expires<30d', 'tls:no-pq']

const L = messages(
  {
    client: 'Client',
    project: 'Project',
    account: 'Account',
    provider: 'Provider',
    region: 'Region',
    resource: 'Resource',
    version: 'Version',
    match: 'Match',
    results: 'Results',
    weak: 'weak',
    deleted: (d: string) => `deleted ${d}`,
    private: 'private',
    public: 'public',
    title: 'Search',
    placeholder: 'IP, CIDR, FQDN, name, software and version (php 7.4), * or filters (type:, provider:, client:, software:, cert:, tag:, attr:, deleted:true…)',
    submit: 'Search',
    examples: 'Examples:',
    ungrouped: 'Ungrouped',
    byClient: 'By client',
    byProject: 'By project',
    byAccount: 'By account',
    total: (n: string, capped: boolean, resources: boolean) => `${capped ? `More than ${n}` : n} ${resources ? 'resources' : 'results'}`,
    alsoSoftware: (pkg: string, n: string) => `“${pkg}” is also installed software on ${n} resources.`,
    searchSoftware: 'Search as software',
    certsHere: (n: number) => `This name has certificates in ${num(n)} ${n === 1 ? 'location' : 'locations'}.`,
    searchCerts: 'Search certificates',
    unlinkedCerts: (n: string) => `Also, ${n} certificates match in agents not linked to a machine or cluster: they are listed in`,
    certificates: 'Certificates',
    notInventoriedTitle: 'Resources without a complete internal inventory in this scope',
    notInventoried: 'Not appearing here does not mean not having it: these resources could not be fully inventoried.',
    noResourceHasValue: 'No resource has this value.',
    noActiveTitle: 'No results among active resources',
    noActive: 'The search only looks at active resources. You can repeat it including the deleted ones.',
    searchDeleted: 'Also search deleted resources',
    noDeleted: 'No results, not even among deleted resources.',
    indeterminate: (n: string) => `Indeterminate (${n})`,
    indeterminateHint: 'Their version has less detail than the search asks for (for example, 15 versus “< 15.5”): they may or may not match.',
    loadMore: 'Load more',
    elementsTitle: 'Clients, projects and accounts with this value',
    moreThan: (n: number) => `more than ${n}`,
    level: 'Level',
    name: 'Name',
    within: 'Within',
    value: 'Value',
    unassigned: 'Unassigned',
    or: ' or ',
    explain: {
      ip: (v: string) => `exact IP: ${v}`,
      cidr: (v: string) => `resources with an IP in ${v}`,
      fqdn: (v: string) => `exact FQDN: ${v}`,
      fqdn_suffix: (v: string) => `FQDN ending in .${v}`,
      fqdn_part: (v: string) => `FQDN containing ${v}`,
      no_exact_fqdn: 'no exact match',
      all: () => 'all resources',
      version: (p: string, c: string) => `${p} ${c} in managed services and installed software (part by part; versions with less detail are listed apart)`,
      software_any: (p: string) => `installed software: ${p}, any version`,
      software: (p: string, c: string) => `installed software: ${p} ${c} (by the version rules of its ecosystem)`,
      cert_name: (v: string) => `certificates with a name containing ${v}`,
      cert_all: () => 'all certificates',
      cert_expired: () => 'expired certificates',
      cert_expiring: () => 'certificates about to expire (policy threshold)',
      cert_expires: (d: string) => `certificates expiring in less than ${d} days`,
      cert_weak: () => 'weak certificates according to the policy',
      cert_wildcard: (v: string) => `certificates for ${v} or any name under it`,
      cert_domain: (v: string) => `certificates valid for ${v}`,
      cert_issuer: (v: string) => `certificates with an issuer containing ${v}`,
      cert_alg: (v: string) => `certificates with algorithm ${v}`,
      cert_sha256: (v: string) => `certificate with fingerprint ${v}`,
      crypto_name: (v: string) => `keys and listeners of resources whose name contains ${v}`,
      key_all: () => 'all KMS keys',
      key_alg: (v: string) => `keys with algorithm ${v}`,
      key_quantum_vulnerable: () => 'keys vulnerable to a quantum computer (RSA, elliptic curves)',
      key_quantum_safe: () => 'keys resistant to a quantum computer (symmetric and post-quantum)',
      key_usage: (v: string) => `keys for ${v}`,
      key_managed: (v: string) => (v === 'provider' ? 'keys managed by the provider' : 'customer managed keys'),
      tls_all: () => 'all TLS listeners of load balancers and CDNs',
      tls_weak: () => 'TLS listeners that are weak according to the TLS policy',
      tls_older: (v: string) => `TLS listeners that accept a version older than ${v}`,
      tls_version: (v: string) => `TLS listeners that accept ${v === 'ssl3' ? 'SSL 3.0' : `TLS ${v}`}`,
      tls_pq: () => 'TLS listeners with post-quantum key exchange',
      tls_no_pq: () => 'TLS listeners without post-quantum key exchange',
      tls_policy: (v: string) => `TLS listeners with a policy containing ${v}`,
      tls_cipher: (v: string) => `TLS listeners that accept a cipher suite containing ${v}`,
      text_prefix: (v: string) => `name or identifier starting with ${v}`,
      text: (v: string) => `name or identifier containing ${v}`,
      filter_type: (v: string) => `type: ${v}`,
      filter_provider: (v: string) => `provider: ${v}`,
      filter_region: (v: string) => `region: ${v}`,
      filter_client: (v: string) => `client: ${v}`,
      filter_project: (v: string) => `project: ${v}`,
      filter_account: (v: string) => `account: ${v}`,
      filter_product: (v: string) => `product: ${v}`,
      filter_version: (v: string) => `version: ${v}`,
      tag_key: (k: string) => `with the tag ${k}`,
      tag: (k: string, v: string) => `tag ${k} = ${v}`,
      attr_any: (n: string) => `attribute ${n} with any value`,
      attr: (n: string, op: string, v: string) => `attribute ${n} ${op} ${v}`,
      deleted: () => 'includes deleted resources',
      active_only: () => 'active resources only',
    } as Record<string, ((...a: string[]) => string) | string>,
  },
  {
    client: 'Cliente',
    project: 'Proyecto',
    account: 'Cuenta',
    provider: 'Proveedor',
    region: 'Región',
    resource: 'Recurso',
    version: 'Versión',
    match: 'Coincidencia',
    results: 'Resultados',
    weak: 'débil',
    deleted: (d) => `eliminado ${d}`,
    private: 'privada',
    public: 'pública',
    title: 'Búsqueda',
    placeholder: 'IP, CIDR, FQDN, nombre, software y versión (php 7.4), * o filtros (type:, provider:, client:, software:, cert:, tag:, attr:, deleted:true…)',
    submit: 'Buscar',
    examples: 'Ejemplos:',
    ungrouped: 'Sin agrupar',
    byClient: 'Por cliente',
    byProject: 'Por proyecto',
    byAccount: 'Por cuenta',
    total: (n, capped, resources) => `${capped ? `Más de ${n}` : n} ${resources ? 'recursos' : 'resultados'}`,
    alsoSoftware: (pkg, n) => `«${pkg}» también es software instalado en ${n} recursos.`,
    searchSoftware: 'Buscar como software',
    certsHere: (n) => `Este nombre tiene certificados en ${num(n)} ${n === 1 ? 'ubicación' : 'ubicaciones'}.`,
    searchCerts: 'Buscar certificados',
    unlinkedCerts: (n) => `Además, ${n} certificados coinciden en agentes sin asociar a una máquina o cluster: se ven en`,
    certificates: 'Certificados',
    notInventoriedTitle: 'Recursos sin inventario interno completo en este ámbito',
    notInventoried: 'No aparecer aquí no significa no tenerlo: estos recursos no se han podido inventariar del todo.',
    noResourceHasValue: 'Ningún recurso tiene este valor.',
    noActiveTitle: 'Sin resultados en recursos activos',
    noActive: 'La búsqueda solo mira recursos activos. Puedes repetirla incluyendo los eliminados.',
    searchDeleted: 'Buscar también en recursos eliminados',
    noDeleted: 'Sin resultados, tampoco entre los eliminados.',
    indeterminate: (n) => `Indeterminadas (${n})`,
    indeterminateHint: 'Su versión tiene menos detalle del que pide la búsqueda (por ejemplo, 15 frente a «< 15.5»): podrían coincidir o no.',
    loadMore: 'Cargar más',
    elementsTitle: 'Clientes, proyectos y cuentas con este valor',
    moreThan: (n) => `más de ${n}`,
    level: 'Nivel',
    name: 'Nombre',
    within: 'Dentro de',
    value: 'Valor',
    unassigned: 'Sin asignar',
    or: ' o ',
    explain: {
      ip: (v: string) => `IP exacta: ${v}`,
      cidr: (v: string) => `recursos con alguna IP en ${v}`,
      fqdn: (v: string) => `FQDN exacto: ${v}`,
      fqdn_suffix: (v: string) => `FQDN terminado en .${v}`,
      fqdn_part: (v: string) => `FQDN que contiene ${v}`,
      no_exact_fqdn: 'sin coincidencia exacta',
      all: () => 'todos los recursos',
      version: (p: string, c: string) => `${p} ${c} en servicios gestionados y software instalado (número a número; las versiones con menos detalle van aparte)`,
      software_any: (p: string) => `software instalado: ${p}, cualquier versión`,
      software: (p: string, c: string) => `software instalado: ${p} ${c} (según las reglas de versión de su ecosistema)`,
      cert_name: (v: string) => `certificados con un nombre que contiene ${v}`,
      cert_all: () => 'todos los certificados',
      cert_expired: () => 'certificados caducados',
      cert_expiring: () => 'certificados próximos a caducar (umbral de la política)',
      cert_expires: (d: string) => `certificados que caducan en menos de ${d} días`,
      cert_weak: () => 'certificados débiles según la política',
      cert_wildcard: (v: string) => `certificados para ${v} o cualquier nombre bajo él`,
      cert_domain: (v: string) => `certificados válidos para ${v}`,
      cert_issuer: (v: string) => `certificados con un emisor que contiene ${v}`,
      cert_alg: (v: string) => `certificados con algoritmo ${v}`,
      cert_sha256: (v: string) => `certificado con huella ${v}`,
      crypto_name: (v: string) => `claves y listeners de recursos cuyo nombre contiene ${v}`,
      key_all: () => 'todas las claves de KMS',
      key_alg: (v: string) => `claves con algoritmo ${v}`,
      key_quantum_vulnerable: () => 'claves vulnerables a un ordenador cuántico (RSA, curvas elípticas)',
      key_quantum_safe: () => 'claves resistentes a un ordenador cuántico (simétricas y poscuánticas)',
      key_usage: (v: string) => `claves de ${({ encrypt: 'cifrado', sign: 'firma', mac: 'MAC', key_agreement: 'acuerdo de claves', kem: 'encapsulado de claves', wrap: 'envoltura de claves' } as Record<string, string>)[v] ?? v}`,
      key_managed: (v: string) => (v === 'provider' ? 'claves gestionadas por el proveedor' : 'claves gestionadas por el cliente'),
      tls_all: () => 'todos los listeners TLS de balanceadores y CDN',
      tls_weak: () => 'listeners TLS débiles según la política TLS',
      tls_older: (v: string) => `listeners TLS que aceptan una versión anterior a ${v}`,
      tls_version: (v: string) => `listeners TLS que aceptan ${v === 'ssl3' ? 'SSL 3.0' : `TLS ${v}`}`,
      tls_pq: () => 'listeners TLS con intercambio de claves poscuántico',
      tls_no_pq: () => 'listeners TLS sin intercambio de claves poscuántico',
      tls_policy: (v: string) => `listeners TLS con una política que contiene ${v}`,
      tls_cipher: (v: string) => `listeners TLS que aceptan una suite que contiene ${v}`,
      text_prefix: (v: string) => `nombre o identificador que empieza por ${v}`,
      text: (v: string) => `nombre o identificador que contiene ${v}`,
      filter_type: (v: string) => `tipo: ${v}`,
      filter_provider: (v: string) => `proveedor: ${v}`,
      filter_region: (v: string) => `región: ${v}`,
      filter_client: (v: string) => `cliente: ${v}`,
      filter_project: (v: string) => `proyecto: ${v}`,
      filter_account: (v: string) => `cuenta: ${v}`,
      filter_product: (v: string) => `producto: ${v}`,
      filter_version: (v: string) => `versión: ${v}`,
      tag_key: (k: string) => `con el tag ${k}`,
      tag: (k: string, v: string) => `tag ${k} = ${v}`,
      attr_any: (n: string) => `atributo ${n} con cualquier valor`,
      attr: (n: string, op: string, v: string) => `atributo ${n} ${op} ${v}`,
      deleted: () => 'incluye recursos eliminados',
      active_only: () => 'solo recursos activos',
    },
  },
)

// explainText words one part of how the server understood the query; filter values are joined with "or".
function explainText(e: SearchExplain): string {
  const t = L()
  const m = t.explain[e.key]
  if (m === undefined) return [e.key, ...(e.args ?? [])].join(' ')
  if (typeof m === 'string') return m
  const args = e.args ?? []
  if (e.key.startsWith('filter_')) {
    const label = e.key === 'filter_type' ? typeSingular : e.key === 'filter_provider' ? providerLabel : (v: string) => v
    return m(args.map(label).join(t.or))
  }
  return m(...args)
}

function withDeleted(q: string) {
  return /\bdeleted:true\b/.test(q) ? q : `${q} deleted:true`
}

function GroupTable({ groups, by }: { groups: SearchGroup[]; by: string }) {
  const t = L()
  return (
    <Table striped withTableBorder>
      <Table.Thead>
        <Table.Tr>
          {by !== 'client' && <Table.Th>{t.client}</Table.Th>}
          {by === 'account' && <Table.Th>{t.project}</Table.Th>}
          <Table.Th>{by === 'client' ? t.client : by === 'project' ? t.project : t.account}</Table.Th>
          <Table.Th ta="right">{t.results}</Table.Th>
        </Table.Tr>
      </Table.Thead>
      <Table.Tbody>
        {groups.map((g) => (
          <Table.Tr key={g.id}>
            {by !== 'client' && <Table.Td>{g.client}</Table.Td>}
            {by === 'account' && <Table.Td>{g.project}</Table.Td>}
            <Table.Td>
              {by === 'client' ? <Anchor component={Link} to={`/clients/${g.id}`}>{g.name}</Anchor>
                : by === 'account' ? <Anchor component={Link} to={`/accounts/${g.id}`}>{g.name}</Anchor> : g.name}
            </Table.Td>
            <Table.Td ta="right">{num(g.count)}</Table.Td>
          </Table.Tr>
        ))}
      </Table.Tbody>
    </Table>
  )
}

function Software({ items }: { items: SoftwareMatch[] }) {
  return (
    <Stack gap={4}>
      {items.map((m, i) => (
        <div key={i}>
          <Text size="sm" ff="monospace">{m.package} {m.version}</Text>
          <Text size="xs" c="dimmed">{origin(m)}</Text>
          {m.image && <Text size="xs" c="dimmed" ff="monospace" title={m.image}>{shortImage(m.image)}</Text>}
        </div>
      ))}
    </Stack>
  )
}

function Certs({ items }: { items: CertMatch[] }) {
  const t = L()
  return (
    <Stack gap={4}>
      {items.map((c, i) => (
        <div key={i}>
          <Group gap={4}>
            <Text size="sm" ff="monospace">{certName(c)}</Text>
            {c.status && c.status !== 'valid' && <Badge size="xs" variant="light" color={certStatusColor[c.status]}>{certStatusLabel[c.status]}</Badge>}
            {(c.weak ?? []).length > 0 && <Badge size="xs" variant="light" color="red">{t.weak}</Badge>}
          </Group>
          <Text size="xs" c="dimmed">
            {c.key ? <Anchor component={Link} to={`/certificates/${c.key}`} size="xs">{expiryText(c.not_after)}</Anchor> : expiryText(c.not_after)}
            {' · '}{keyLabel(c)}{c.location ? ` · ${c.location}` : ''}
          </Text>
        </div>
      ))}
    </Stack>
  )
}

function Crypto({ items }: { items: CryptoMatch[] }) {
  const c = cryptoText()
  return (
    <Stack gap={4}>
      {items.map((m, i) =>
        m.kind === 'key' ? (
          <div key={i}>
            <Group gap={4}>
              <Text size="sm" ff="monospace">{algorithmLabel(m)}</Text>
              {m.quantum_vulnerable && <Badge size="xs" variant="light" color="orange">{c.quantumVulnerable}</Badge>}
            </Group>
            <Text size="xs" c="dimmed">{[m.usage && (c.usage[m.usage] ?? m.usage), m.managed_by && c.managed[m.managed_by]].filter(Boolean).join(' · ')}</Text>
          </div>
        ) : (
          <div key={i}>
            <Group gap={4}>
              <Text size="sm" ff="monospace">{m.name}</Text>
              <TLSBadges m={m} />
            </Group>
            <Text size="xs" c="dimmed">{m.policy} · {protocolsLabel(m.protocols)}</Text>
          </div>
        ),
      )}
    </Stack>
  )
}

function ResultRow({ r, showVersion }: { r: SearchResult; showVersion?: boolean }) {
  const t = L()
  return (
    <Table.Tr style={r.deleted_at ? { opacity: 0.7 } : undefined}>
      <Table.Td>
        <Anchor component={Link} to={`/clients/${r.client.id}`}>{r.client.name}</Anchor>
      </Table.Td>
      <Table.Td>{r.project.name}</Table.Td>
      <Table.Td>
        <Anchor component={Link} to={`/accounts/${r.account.id}`}>{r.account.name}</Anchor>
        <Text size="xs" c="dimmed">{r.account.external_id}</Text>
      </Table.Td>
      <Table.Td>{providerLabel(r.provider)}</Table.Td>
      <Table.Td>{r.region}</Table.Td>
      <Table.Td>
        <Anchor component={Link} to={`/resources/${r.resource_id}`}>{r.name || r.native_id}</Anchor>
        <Text size="xs" c="dimmed" component="div">
          <TypeLabel type={r.normalized_type} label={typeSingular(r.normalized_type)} /> · {r.native_id}
        </Text>
        {r.deleted_at && (
          <Badge color="red" variant="light" leftSection={<IconTrash size={12} />}>
            {t.deleted(fmtDate(r.deleted_at))}
          </Badge>
        )}
      </Table.Td>
      <Table.Td>
        {showVersion && r.version && !r.software && <Text size="sm" ff="monospace">{r.version}</Text>}
        {r.software && <Software items={r.software} />}
        {r.certificates && <Certs items={r.certificates} />}
        {r.crypto && <Crypto items={r.crypto} />}
        {r.match && (
          <>
            <Text size="sm" ff="monospace">{r.match.value.replace(/\/(32|128)$/, '')}</Text>
            {r.match.ip_kind && <Text size="xs" c="dimmed">{r.match.ip_kind === 'private' ? t.private : t.public}</Text>}
            {r.match.valid_to && (
              <Text size="xs" c="dimmed">
                {fmtDate(r.match.valid_from)} – {fmtDate(r.match.valid_to)}
              </Text>
            )}
          </>
        )}
      </Table.Td>
    </Table.Tr>
  )
}

export function SearchPage() {
  const t = L()
  const [params, setParams] = useSearchParams()
  const q = params.get('q') ?? ''
  const groupBy = params.get('group') ?? 'none'
  const [input, setInput] = useState(q)
  const [page, setPage] = useState<Page | null>(null)
  const [extra, setExtra] = useState<SearchResult[]>([])
  const [cursor, setCursor] = useState<string | undefined>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    setInput(q)
    if (!q.trim()) {
      setPage(null)
      return
    }
    let cancelled = false
    setBusy(true)
    setError('')
    const group = groupBy === 'none' ? '' : `&group_by=${groupBy}`
    api
      .get<Page>(`/search?q=${encodeURIComponent(q)}${group}`)
      .then((p) => {
        if (cancelled) return
        setPage(p)
        setExtra([])
        setCursor(p.next_cursor)
      })
      .catch((e) => !cancelled && setError(errorMessage(e)))
      .finally(() => !cancelled && setBusy(false))
    return () => {
      cancelled = true
    }
  }, [q, groupBy])

  const run = (e?: FormEvent, query = input) => {
    e?.preventDefault()
    const next = new URLSearchParams(params)
    next.set('q', query)
    setParams(next)
  }

  const more = async () => {
    if (!cursor) return
    setBusy(true)
    try {
      const p = await api.get<Page>(`/search?q=${encodeURIComponent(q)}&cursor=${cursor}`)
      setExtra((x) => [...x, ...p.results])
      setCursor(p.next_cursor)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  const results = page ? [...page.results, ...extra] : []
  const isVersion = page?.query.kind === 'version' || page?.query.kind === 'software'
  return (
    <Stack>
      <Title order={2}>{t.title}</Title>
      <form onSubmit={run}>
        <Group align="flex-end">
          <TextInput
            flex={1}
            size="md"
            placeholder={t.placeholder}
            value={input}
            onChange={(e) => setInput(e.currentTarget.value)}
            leftSection={<IconSearch size={18} />}
            autoFocus
          />
          <Button type="submit" size="md" loading={busy}>
            {t.submit}
          </Button>
        </Group>
      </form>
      {!page && !error && (
        <Group gap="xs">
          <Text size="sm" c="dimmed">{t.examples}</Text>
          {examples.map((ex) => (
            <Badge key={ex} variant="outline" style={{ cursor: 'pointer', textTransform: 'none' }} onClick={() => run(undefined, ex)}>
              {ex}
            </Badge>
          ))}
        </Group>
      )}
      {error && <Alert color="red">{error}</Alert>}
      {page && (
        <>
          <Group justify="space-between">
            <Group gap="xs">
              {page.query.explain.map((x, i) => (
                <Badge key={i} variant="light" style={{ textTransform: 'none' }}>{explainText(x)}</Badge>
              ))}
            </Group>
            <SegmentedControl
              size="xs"
              value={groupBy}
              onChange={(v) => {
                const next = new URLSearchParams(params)
                if (v === 'none') next.delete('group')
                else next.set('group', v)
                setParams(next)
              }}
              data={[
                { value: 'none', label: t.ungrouped },
                { value: 'client', label: t.byClient },
                { value: 'project', label: t.byProject },
                { value: 'account', label: t.byAccount },
              ]}
            />
          </Group>
          {page.elements && page.elements.length > 0 && <Elements items={page.elements} capped={!!page.elements_capped} />}
          <Text size="sm" c="dimmed">
            {t.total(num(page.total), !!page.total_capped, !!page.elements?.length)}
          </Text>
          {page.software && (
            <Alert color="blue" variant="light">
              <Group justify="space-between">
                <Text size="sm">
                  {t.alsoSoftware(page.software.package, num(page.software.resources))}
                </Text>
                <Button size="xs" variant="light" onClick={() => run(undefined, `software:${page.software?.package}`)}>
                  {t.searchSoftware}
                </Button>
              </Group>
            </Alert>
          )}
          {page.certificates && (
            <Alert color="blue" variant="light">
              <Group justify="space-between">
                <Text size="sm">{t.certsHere(page.certificates.count)}</Text>
                <Button size="xs" variant="light" onClick={() => run(undefined, page.certificates?.query)}>
                  {t.searchCerts}
                </Button>
              </Group>
            </Alert>
          )}
          {!!page.certificates_unlinked && (
            <Alert color="gray" variant="light">
              <Text size="sm">
                {t.unlinkedCerts(num(page.certificates_unlinked))}{' '}
                <Anchor component={Link} to="/certificates">{t.certificates}</Anchor>.
              </Text>
            </Alert>
          )}
          {page.not_inventoried && page.not_inventoried.length > 0 && (
            <Alert color="gray" variant="light" title={t.notInventoriedTitle}>
              <Text size="sm" mb={6}>{t.notInventoried}</Text>
              <Group gap="xs">
                {page.not_inventoried.map((g) => (
                  <Badge key={g.status} color={inventoryStatusColor[g.status]} variant="light" style={{ textTransform: 'none' }}>
                    {inventoryStatusLabel[g.status] ?? g.status}: {num(g.count)}
                  </Badge>
                ))}
              </Group>
            </Alert>
          )}
          {page.groups && page.groups.length > 0 && <GroupTable groups={page.groups} by={groupBy} />}
          {results.length === 0 && page.elements && page.elements.length > 0 && <Text size="sm" c="dimmed">{t.noResourceHasValue}</Text>}
          {results.length === 0 && !page.query.deleted && !page.elements?.length && (
            <Alert color="gray" title={t.noActiveTitle}>
              <Group justify="space-between">
                <Text size="sm">{t.noActive}</Text>
                <Button size="xs" variant="light" leftSection={<IconTrash size={14} />} onClick={() => run(undefined, withDeleted(q))}>
                  {t.searchDeleted}
                </Button>
              </Group>
            </Alert>
          )}
          {results.length === 0 && page.query.deleted && <Alert color="gray">{t.noDeleted}</Alert>}
          {results.length > 0 && (
            <Table striped highlightOnHover withTableBorder>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t.client}</Table.Th>
                  <Table.Th>{t.project}</Table.Th>
                  <Table.Th>{t.account}</Table.Th>
                  <Table.Th>{t.provider}</Table.Th>
                  <Table.Th>{t.region}</Table.Th>
                  <Table.Th>{t.resource}</Table.Th>
                  <Table.Th>{isVersion ? t.version : t.match}</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {results.map((r, i) => (
                  <ResultRow key={`${r.resource_id}-${r.match?.value ?? ''}-${i}`} r={r} showVersion={isVersion} />
                ))}
              </Table.Tbody>
            </Table>
          )}
          {page.indeterminate && page.indeterminate.length > 0 && (
            <Stack gap={6}>
              <Title order={4}>{t.indeterminate(num(page.indeterminate_total ?? 0))}</Title>
              <Text size="sm" c="dimmed">
                {t.indeterminateHint}
              </Text>
              <Table striped withTableBorder>
                <Table.Thead>
                  <Table.Tr>
                    <Table.Th>{t.client}</Table.Th>
                    <Table.Th>{t.project}</Table.Th>
                    <Table.Th>{t.account}</Table.Th>
                    <Table.Th>{t.provider}</Table.Th>
                    <Table.Th>{t.region}</Table.Th>
                    <Table.Th>{t.resource}</Table.Th>
                    <Table.Th>{t.version}</Table.Th>
                  </Table.Tr>
                </Table.Thead>
                <Table.Tbody>
                  {page.indeterminate.map((r) => (
                    <ResultRow key={r.resource_id} r={r} showVersion />
                  ))}
                </Table.Tbody>
              </Table>
            </Stack>
          )}
          {cursor && (
            <Button variant="default" onClick={more} loading={busy}>
              {t.loadMore}
            </Button>
          )}
        </>
      )}
    </Stack>
  )
}

const elementPath = { client: 'clients', project: 'projects', account: 'accounts' }

// Elements lists the clients, projects and accounts that have the attribute value themselves.
function Elements({ items, capped }: { items: SearchElement[]; capped: boolean }) {
  const t = L()
  const elementLabel = { client: t.client, project: t.project, account: t.account }
  return (
    <section className="cm-panel">
      <h2 className="cm-panel-title">
        {t.elementsTitle}
        <small>{capped ? t.moreThan(items.length) : items.length}</small>
      </h2>
      <table className="cm-table">
        <thead>
          <tr>
            <th>{t.level}</th>
            <th>{t.name}</th>
            <th>{t.within}</th>
            <th>{t.value}</th>
          </tr>
        </thead>
        <tbody>
          {items.map((e) => (
            <tr key={`${e.level}-${e.id}`}>
              <td>{elementLabel[e.level]}</td>
              <td>
                <Link className="cm-link" to={`/${elementPath[e.level]}/${e.id}`}>{e.name}</Link>
              </td>
              <td>{[e.client, e.project].filter(Boolean).join(' / ') || (e.level === 'account' ? t.unassigned : '—')}</td>
              <td>{e.value}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}
