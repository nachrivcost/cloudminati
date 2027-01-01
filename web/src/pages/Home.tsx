import { Button, Group, Stack, Text, TextInput, UnstyledButton } from '@mantine/core'
import { IconSearch } from '@tabler/icons-react'
import { useQuery } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { api, type Overview as Data } from '../api'
import { Overview } from '../components/Overview'
import { PageHeader } from '../components/PageHeader'
import { ago } from '../format'
import { messages, num } from '../i18n'

const L = messages(
  {
    title: 'Global inventory',
    subtitle: (clients: string, accounts: string) => `${clients} clients · ${accounts} accounts`,
    oldest: (a: string) => ` · oldest sync ${a}`,
    placeholder: 'IP, FQDN or name',
    searchLabel: 'Search across all clients',
    search: 'Search',
    try: 'Try:',
  },
  {
    title: 'Inventario global',
    subtitle: (clients, accounts) => `${clients} clientes · ${accounts} cuentas`,
    oldest: (a) => ` · sync más antigua ${a}`,
    placeholder: 'IP, FQDN o nombre',
    searchLabel: 'Buscar en todos los clientes',
    search: 'Buscar',
    try: 'Prueba:',
  },
)

const examples = ['10.0.3.15', '10.0.0.0/16', '*.rds.amazonaws.com', 'web-prod', 'type:k8s_cluster', 'tag:env=prod']

export function HomePage() {
  const t = L()
  const navigate = useNavigate()
  const [q, setQ] = useState('')
  const { data } = useQuery({ queryKey: ['overview', 'global'], queryFn: () => api.get<Data>('/overview') })
  const go = (query: string) => query.trim() && navigate(`/search?q=${encodeURIComponent(query.trim())}`)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    go(q)
  }
  return (
    <Stack gap="lg">
      <PageHeader
        title={t.title}
        subtitle={
          data
            ? `${t.subtitle(num(data.clients), num(data.accounts))}${data.health.oldest_sync_at ? t.oldest(ago(data.health.oldest_sync_at)) : ''}`
            : undefined
        }
      />
      <section className="cm-panel" style={{ padding: 20 }}>
        <form onSubmit={submit} role="search">
          <Group gap="sm" wrap="nowrap">
            <TextInput
              flex={1}
              size="md"
              value={q}
              onChange={(e) => setQ(e.currentTarget.value)}
              placeholder={t.placeholder}
              aria-label={t.searchLabel}
              leftSection={<IconSearch size={18} />}
              autoFocus
            />
            <Button type="submit" size="md">
              {t.search}
            </Button>
          </Group>
        </form>
        <Group gap={6} mt="sm">
          <Text size="sm" c="dimmed">
            {t.try}
          </Text>
          {examples.map((ex) => (
            <UnstyledButton key={ex} className="cm-pill muted" style={{ fontFamily: 'ui-monospace, SFMono-Regular, Menlo, monospace', fontWeight: 500 }} onClick={() => go(ex)}>
              {ex}
            </UnstyledButton>
          ))}
        </Group>
      </section>
      {data && <Overview d={data} />}
    </Stack>
  )
}
