import { Anchor, Badge, Breadcrumbs, Button, Card, Code, Group, Modal, SimpleGrid, Stack, Table, Text, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import { api, type Period, type Resource } from '../api'
import { useAuth } from '../auth'
import { notifyError, notifyOK } from '../components/errors'
import { History } from '../components/History'
import { Inventory } from '../components/Inventory'
import { ResourceCerts } from '../components/ResourceCerts'
import { ResourceCrypto } from '../components/ResourceCrypto'
import { ago, fmtDate, providerLabel, typeSingular } from '../format'
import { CustomAttributes } from '../components/CustomAttributes'
import { Notes } from '../components/Notes'
import { messages } from '../i18n'

const L = messages(
  {
    private: 'private',
    public: 'public',
    deletedPermanently: 'Resource permanently deleted',
    deleted: (d: string) => `deleted ${d}`,
    reconstructed: 'reconstructed from audit · partial data',
    deletePermanently: 'Delete permanently',
    deleteWarning: 'This deleted resource and all its history will be deleted. This cannot be undone.',
    cancel: 'Cancel',
    delete: 'Delete',
    lastSyncData: 'Data from the last sync:',
    never: 'never',
    provider: 'Provider',
    identifier: 'Identifier',
    region: 'Region',
    status: 'Status',
    version: 'Version',
    account: 'Account',
    firstSeen: 'First seen',
    createdAtProvider: 'Created at the provider',
    lastChange: 'Last change',
    providerAttributes: 'Provider attributes',
  },
  {
    private: 'privada',
    public: 'pública',
    deletedPermanently: 'Recurso borrado definitivamente',
    deleted: (d) => `eliminado ${d}`,
    reconstructed: 'reconstruido desde auditoría · datos parciales',
    deletePermanently: 'Borrar definitivamente',
    deleteWarning: 'Se borrarán este recurso eliminado y todo su histórico. No se puede deshacer.',
    cancel: 'Cancelar',
    delete: 'Borrar',
    lastSyncData: 'Datos de la última sincronización:',
    never: 'nunca',
    provider: 'Proveedor',
    identifier: 'Identificador',
    region: 'Región',
    status: 'Estado',
    version: 'Versión',
    account: 'Cuenta',
    firstSeen: 'Visto por primera vez',
    createdAtProvider: 'Creado en el proveedor',
    lastChange: 'Último cambio',
    providerAttributes: 'Atributos del proveedor',
  },
)

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <Group align="flex-start" wrap="nowrap">
      <Text w={170} c="dimmed" size="sm">{label}</Text>
      <div style={{ minWidth: 0, wordBreak: 'break-all' }}>{children}</div>
    </Group>
  )
}

function Periods({ items }: { items: Period[] }) {
  const t = L()
  if (items.length === 0) return <Text size="sm" c="dimmed">—</Text>
  return (
    <Stack gap={2}>
      {items.map((p, i) => (
        <Text key={i} size="sm" ff="monospace" c={p.valid_to ? 'dimmed' : undefined}>
          {p.value}
          {p.kind && ` (${p.kind === 'private' ? t.private : t.public})`}
          {p.valid_to && ` · ${fmtDate(p.valid_from)} – ${fmtDate(p.valid_to)}`}
        </Text>
      ))}
    </Stack>
  )
}

function value(v: unknown): string {
  if (v === null || v === undefined) return '—'
  if (typeof v === 'string') return v
  return JSON.stringify(v)
}

export function ResourcePage() {
  const t = L()
  const { id } = useParams()
  const { user } = useAuth()
  const navigate = useNavigate()
  const [removing, { open: askRemove, close: cancelRemove }] = useDisclosure()
  const { data: r } = useQuery({ queryKey: ['resource', id], queryFn: () => api.get<Resource>(`/resources/${id}`) })
  if (!r) return null
  const remove = async () => {
    try {
      await api.del(`/resources/${r.id}`)
      notifyOK(t.deletedPermanently)
      navigate(`/accounts/${r.account.id}`)
    } catch (e) {
      notifyError(e)
    }
  }
  const label = typeSingular(r.normalized_type)
  return (
    <Stack>
      <Breadcrumbs>
        {r.client && <Anchor component={Link} to={`/clients/${r.client.id}`}>{r.client.name}</Anchor>}
        {r.project && <Text>{r.project.name}</Text>}
        <Anchor component={Link} to={`/accounts/${r.account.id}`}>{r.account.name}</Anchor>
      </Breadcrumbs>
      <Group>
        <Title order={2}>{r.name || r.native_id}</Title>
        <Badge variant="light">{label}</Badge>
        {r.deleted_at && <Badge color="red">{t.deleted(fmtDate(r.deleted_at))}</Badge>}
        {r.reconstructed && <Badge color="yellow" variant="light">{t.reconstructed}</Badge>}
        {r.deleted_at && user?.role === 'admin' && (
          <Button size="xs" color="red" variant="light" ml="auto" onClick={askRemove}>{t.deletePermanently}</Button>
        )}
      </Group>
      <Modal opened={removing} onClose={cancelRemove} title={t.deletePermanently}>
        <Stack>
          <Text size="sm">{t.deleteWarning}</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={cancelRemove}>{t.cancel}</Button>
            <Button color="red" onClick={remove}>{t.delete}</Button>
          </Group>
        </Stack>
      </Modal>
      <Text size="sm" c="dimmed">
        {t.lastSyncData} {r.last_sync_at ? `${fmtDate(r.last_sync_at)} (${ago(r.last_sync_at)})` : t.never}
      </Text>
      <SimpleGrid cols={{ base: 1, lg: 2 }}>
        <Card withBorder>
          <Stack gap={6}>
            <Row label={t.provider}>{providerLabel(r.provider)} · <Code>{r.provider_type}</Code></Row>
            <Row label={t.identifier}><Code>{r.native_id}</Code></Row>
            {r.arn_or_self_link && <Row label="ARN"><Code>{r.arn_or_self_link}</Code></Row>}
            <Row label={t.region}>{r.region}</Row>
            <Row label={t.status}>{r.state || '—'}</Row>
            {r.version && <Row label={t.version}>{r.version.raw} {r.version.product && `(${r.version.product})`}</Row>}
            <Row label={t.account}>{r.account.name} · {r.account.external_id}</Row>
            <Row label={t.firstSeen}>{fmtDate(r.first_seen_at)}</Row>
            {r.created_at_provider && <Row label={t.createdAtProvider}>{fmtDate(r.created_at_provider)}</Row>}
            <Row label={t.lastChange}>{fmtDate(r.last_changed_at)}</Row>
          </Stack>
        </Card>
        <Card withBorder>
          <Stack gap={6}>
            <Row label="IPs"><Periods items={r.ips} /></Row>
            <Row label="FQDNs"><Periods items={r.fqdns} /></Row>
            <Row label="Tags">
              {Object.keys(r.tags).length === 0 ? (
                <Text size="sm" c="dimmed">—</Text>
              ) : (
                <Group gap={4}>
                  {Object.entries(r.tags).map(([k, v]) => (
                    <Badge key={k} variant="outline" style={{ textTransform: 'none' }}>{k}={v}</Badge>
                  ))}
                </Group>
              )}
            </Row>
          </Stack>
        </Card>
      </SimpleGrid>
      <Card withBorder>
        <Text fw={600} mb="xs">{t.providerAttributes}</Text>
        <Table>
          <Table.Tbody>
            {Object.entries(r.attributes).map(([k, v]) => (
              <Table.Tr key={k}>
                <Table.Td w={220}><Code>{k}</Code></Table.Td>
                <Table.Td style={{ wordBreak: 'break-all' }}>{value(v)}</Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      </Card>
      <CustomAttributes level="resource" id={r.id} />
      <Notes level="resource" id={r.id} />
      <ResourceCerts id={r.id} />
      <ResourceCrypto id={r.id} />
      <Inventory id={r.id} />
      <History key={r.id} r={r} />
    </Stack>
  )
}
