import { Card, Stack, Text } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { api, type ResourceCertificates } from '../api'
import { messages } from '../i18n'
import { CertTable } from './CertTable'

const L = messages(
  { title: 'Certificates', own: 'This certificate', uses: 'Uses', agent: 'Found by the agent' },
  { title: 'Certificados', own: 'Este certificado', uses: 'Usa', agent: 'Encontrados por el agente' },
)

// ResourceCerts shows the certificate of a provider certificate resource, those its agent found and
// those a load balancer or CDN uses.
export function ResourceCerts({ id }: { id: number }) {
  const t = L()
  const { data } = useQuery({ queryKey: ['resource-certificates', id], queryFn: () => api.get<ResourceCertificates>(`/resources/${id}/certificates`) })
  if (!data || data.own.length + data.agent.length + data.uses.length === 0) return null
  const block = (title: string, entries: ResourceCertificates['own']) =>
    entries.length > 0 && (
      <div>
        <Text size="sm" c="dimmed" mb={4}>{title}</Text>
        <CertTable entries={entries} showClients={false} />
      </div>
    )
  return (
    <Card withBorder>
      <Text fw={600} mb="xs">{t.title}</Text>
      <Stack gap="md">
        {block(t.own, data.own)}
        {block(t.uses, data.uses)}
        {block(t.agent, data.agent)}
      </Stack>
    </Card>
  )
}
