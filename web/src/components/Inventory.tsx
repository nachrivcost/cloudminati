import { Alert, Badge, Button, Card, Code, Group, SegmentedControl, Stack, Table, Text, TextInput } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type ResourceInventory } from '../api'
import { ago, fmtDate } from '../format'
import { inventoryStatusColor, inventoryStatusLabel, kindLabel, scanStatusLabel } from '../inventory'
import { messages, num } from '../i18n'

const L = messages(
  {
    title: 'Internal inventory',
    agentReport: (name: string) => `Agent report ${name}`,
    inventory: 'Inventory',
    from: (date: string, ago: string) => ` from ${date} (${ago})`,
    image: 'Image',
    use: 'Use',
    scan: 'Scan',
    system: 'System',
    inCluster: 'in the cluster, with its pull secret',
    filter: 'Filter packages',
    all: (k: number) => `All (${k})`,
    runtimes: 'Runtimes',
    libraries: 'Libraries',
    osPackages: 'OS packages',
    truncated: (k: string) => `Showing the first ${k} packages.`,
    package: 'Package',
    version: 'Version',
    type: 'Type',
    ecosystem: 'Ecosystem',
    showing: (a: string, b: string) => `Showing ${a} of ${b}.`,
    showAll: 'Show all',
  },
  {
    title: 'Inventario interno',
    agentReport: (name) => `Informe del agente ${name}`,
    inventory: 'Inventario',
    from: (date, ago) => ` del ${date} (${ago})`,
    image: 'Imagen',
    use: 'Uso',
    scan: 'Escaneo',
    system: 'Sistema',
    inCluster: 'en el cluster, con su secret de pull',
    filter: 'Filtrar paquetes',
    all: (k) => `Todo (${k})`,
    runtimes: 'Runtimes',
    libraries: 'Librerías',
    osPackages: 'Paquetes del SO',
    truncated: (k) => `Se muestran los primeros ${k} paquetes.`,
    package: 'Paquete',
    version: 'Versión',
    type: 'Tipo',
    ecosystem: 'Ecosistema',
    showing: (a, b) => `Mostrando ${a} de ${b}.`,
    showAll: 'Mostrar todos',
  },
)

// Inventory is the internal inventory of a resource: status, images and software.
export function Inventory({ id }: { id: number }) {
  const t = L()
  const { data } = useQuery({ queryKey: ['inventory', id], queryFn: () => api.get<ResourceInventory>(`/resources/${id}/inventory`) })
  const [filter, setFilter] = useState('')
  const [kind, setKind] = useState('all')
  const [all, setAll] = useState(false)
  if (!data || (!data.status && data.images.length === 0 && data.items.length === 0)) return null
  const f = filter.trim().toLowerCase()
  const items = data.items.filter((it) => (kind === 'all' || it.kind === kind) && (!f || it.package.toLowerCase().includes(f)))
  const images = new Map(data.images.map((im) => [im.id, im]))
  const shown = all ? items.slice(0, 2000) : items.slice(0, 50)
  return (
    <Card withBorder>
      <Group mb="xs">
        <Text fw={600}>{t.title}</Text>
        {data.status && (
          <Badge color={inventoryStatusColor[data.status.status]} variant="light">{inventoryStatusLabel[data.status.status]}</Badge>
        )}
      </Group>
      <Stack gap="sm">
        {data.status?.reason && <Text size="sm" c="dimmed">{data.status.reason}</Text>}
        {data.own && (
          <Text size="sm" c="dimmed">
            {data.own.source === 'agent' ? t.agentReport(data.own.agent_name ?? '') : t.inventory}{t.from(fmtDate(data.own.collected_at), ago(data.own.collected_at))}
          </Text>
        )}
        {data.images.length > 0 && (
          <Table withTableBorder>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t.image}</Table.Th>
                <Table.Th>{t.use}</Table.Th>
                <Table.Th>{t.scan}</Table.Th>
                <Table.Th>{t.system}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {data.images.map((im) => (
                <Table.Tr key={`${im.id}-${im.detail}`}>
                  <Table.Td style={{ wordBreak: 'break-all' }}><Code>{im.reference}</Code></Table.Td>
                  <Table.Td>{im.detail || im.via}</Table.Td>
                  <Table.Td>
                    {scanStatusLabel[im.scan_status]}
                    {im.scan_source === 'cluster_agent' && <Text size="xs" c="dimmed">{t.inCluster}</Text>}
                    {im.scanned_at && <Text size="xs" c="dimmed">{fmtDate(im.scanned_at)}</Text>}
                    {im.scan_reason && <Text size="xs" c="red">{im.scan_reason}</Text>}
                  </Table.Td>
                  <Table.Td>{im.os_name ? `${im.os_name} ${im.os_version ?? ''}` : '—'}</Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        )}
        {data.items.length > 0 && (
          <>
            <Group>
              <TextInput size="xs" placeholder={t.filter} value={filter} onChange={(e) => setFilter(e.currentTarget.value)} />
              <SegmentedControl
                size="xs"
                value={kind}
                onChange={setKind}
                data={[
                  { value: 'all', label: t.all(data.items.length) },
                  { value: 'runtime', label: t.runtimes },
                  { value: 'library', label: t.libraries },
                  { value: 'os_package', label: t.osPackages },
                ]}
              />
            </Group>
            {data.truncated && <Alert color="gray">{t.truncated(num(data.items.length))}</Alert>}
            <Table striped withTableBorder>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t.package}</Table.Th>
                  <Table.Th>{t.version}</Table.Th>
                  <Table.Th>{t.type}</Table.Th>
                  <Table.Th>{t.ecosystem}</Table.Th>
                  {data.images.length > 1 && <Table.Th>{t.image}</Table.Th>}
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {shown.map((it, i) => (
                  <Table.Tr key={i}>
                    <Table.Td ff="monospace">{it.package}</Table.Td>
                    <Table.Td ff="monospace">{it.version}</Table.Td>
                    <Table.Td>{kindLabel[it.kind]}</Table.Td>
                    <Table.Td>{it.ecosystem}</Table.Td>
                    {data.images.length > 1 && <Table.Td>{it.image_id ? images.get(it.image_id)?.detail : '—'}</Table.Td>}
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
            {items.length > shown.length && (
              <Group gap="xs">
                <Text size="xs" c="dimmed">{t.showing(num(shown.length), num(items.length))}</Text>
                {!all && <Button size="compact-xs" variant="subtle" onClick={() => setAll(true)}>{t.showAll}</Button>}
              </Group>
            )}
          </>
        )}
      </Stack>
    </Card>
  )
}
