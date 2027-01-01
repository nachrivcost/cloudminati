import { Anchor, Group, SegmentedControl, Stack, Switch, Table, Text, Title } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router'
import { api, type AccountRow } from '../api'
import { ago, providerAccounts, providerLabel, statusLabel } from '../format'
import { messages, num } from '../i18n'

const L = messages(
  {
    lastSync: 'last sync',
    accounts: 'Accounts',
    all: 'All',
    onlyProblems: 'Only with problems',
    loading: 'Loading…',
    count: (n: number) => (n === 1 ? '1 account' : `${n} accounts`),
    account: 'Account',
    clientProject: 'Client › Project',
    provider: 'Provider',
    status: 'Status',
    resources: 'Resources',
    lastSyncCol: 'Last sync',
  },
  {
    lastSync: 'última sync',
    accounts: 'Cuentas',
    all: 'Todas',
    onlyProblems: 'Solo con problemas',
    loading: 'Cargando…',
    count: (n) => `${n} ${n === 1 ? 'cuenta' : 'cuentas'}`,
    account: 'Cuenta',
    clientProject: 'Cliente › Proyecto',
    provider: 'Proveedor',
    status: 'Estado',
    resources: 'Recursos',
    lastSyncCol: 'Última sync',
  },
)

function State({ a }: { a: AccountRow }) {
  const t = L()
  if (a.problem && a.status === 'active') return <span className="cm-pill bad">{t.lastSync} {statusLabel(a.last_sync_status ?? '')}</span>
  const cls = a.problem ? 'bad' : a.status === 'active' ? 'ok' : 'muted'
  return <span className={`cm-pill ${cls}`}>{statusLabel(a.status)}</span>
}

// AccountsPage lists the linked accounts; the overview's account counts link here with the same filters.
export function AccountsPage() {
  const t = L()
  const [params, setParams] = useSearchParams()
  const provider = params.get('provider') ?? ''
  const problems = params.get('problems') === 'true'
  const { data = [], isLoading } = useQuery({
    queryKey: ['account-list', params.toString()],
    queryFn: () => api.get<AccountRow[]>(`/account-list?${params.toString()}`),
  })
  const set = (key: string, value: string) => {
    const next = new URLSearchParams(params)
    if (value) next.set(key, value)
    else next.delete(key)
    setParams(next)
  }
  const scope = data[0] && (params.get('project_id') ? `${data[0].client.name} › ${data[0].project.name}` : params.get('client_id') ? data[0].client.name : '')
  return (
    <Stack>
      <div>
        <Title order={2}>{provider ? providerAccounts(provider) : t.accounts}</Title>
        {scope && <Text c="dimmed">{scope}</Text>}
      </div>
      <Group justify="space-between">
        <SegmentedControl
          size="xs"
          value={provider}
          onChange={(v) => set('provider', v)}
          data={[
            { value: '', label: t.all },
            { value: 'aws', label: 'AWS' },
            { value: 'gcp', label: 'GCP' },
          ]}
        />
        <Switch label={t.onlyProblems} checked={problems} onChange={(e) => set('problems', e.currentTarget.checked ? 'true' : '')} />
      </Group>
      <Text size="sm" c="dimmed">
        {isLoading ? t.loading : t.count(data.length)}
      </Text>
      <Table striped highlightOnHover withTableBorder>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>{t.account}</Table.Th>
            <Table.Th>{t.clientProject}</Table.Th>
            <Table.Th>{t.provider}</Table.Th>
            <Table.Th>{t.status}</Table.Th>
            <Table.Th ta="right">{t.resources}</Table.Th>
            <Table.Th>{t.lastSyncCol}</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {data.map((a) => (
            <Table.Tr key={a.id}>
              <Table.Td>
                <Anchor component={Link} to={`/accounts/${a.id}`} fw={600}>{a.name}</Anchor>
                <Text size="xs" c="dimmed">{a.external_id}</Text>
              </Table.Td>
              <Table.Td>
                <Anchor component={Link} to={`/clients/${a.client.id}`} c="var(--cm-ink)">{a.client.name}</Anchor>
                {' › '}
                <Anchor component={Link} to={`/projects/${a.project.id}`} c="var(--cm-ink)">{a.project.name}</Anchor>
              </Table.Td>
              <Table.Td>{providerLabel(a.provider)}</Table.Td>
              <Table.Td>
                <State a={a} />
              </Table.Td>
              <Table.Td ta="right">
                <Anchor component={Link} to={`/search?q=${encodeURIComponent(`* account:${a.external_id}`)}`} c="var(--cm-ink)">
                  {num(a.resources)}
                </Anchor>
              </Table.Td>
              <Table.Td style={{ whiteSpace: 'nowrap' }}>{a.last_sync_at ? ago(a.last_sync_at) : '—'}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Stack>
  )
}
