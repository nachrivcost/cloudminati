import { Anchor, Badge, Card, Code, Group, SimpleGrid, Stack, Table, Text, Title } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api, type CertDetail } from '../api'
import { CertBadges } from '../components/CertTable'
import { certName, certSourceLabel, expiryText, keyLabel } from '../certs'
import { ago, fmtDate, providerLabel } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    back: '‹ Certificates',
    selfSigned: 'self-signed',
    expires: 'Expires',
    validFrom: 'Valid from',
    key: 'Key',
    signature: 'Signature',
    subject: 'Subject',
    issuer: 'Issuer',
    serial: 'Serial number',
    fingerprint: 'SHA-256 fingerprint',
    noFingerprint: 'no fingerprint: cert-manager read without its secret',
    firstSeen: 'First seen',
    names: (n: number) => `Names (${n})`,
    usedBy: 'Used by',
    locations: (n: number) => `Locations (${n})`,
    source: 'Source',
    resource: 'Resource',
    where: 'Where',
    path: 'Client › Project › Account',
    seen: 'Seen',
    unlinked: 'not linked',
    agent: (name: string) => `agent ${name}`,
  },
  {
    back: '‹ Certificados',
    selfSigned: 'autofirmado',
    expires: 'Caduca',
    validFrom: 'Válido desde',
    key: 'Clave',
    signature: 'Firma',
    subject: 'Sujeto',
    issuer: 'Emisor',
    serial: 'Número de serie',
    fingerprint: 'Huella SHA-256',
    noFingerprint: 'sin huella: cert-manager leído sin su secreto',
    firstSeen: 'Visto por primera vez',
    names: (n) => `Nombres (${n})`,
    usedBy: 'Lo usan',
    locations: (n) => `Ubicaciones (${n})`,
    source: 'Origen',
    resource: 'Recurso',
    where: 'Dónde',
    path: 'Cliente › Proyecto › Cuenta',
    seen: 'Visto',
    unlinked: 'sin asociar',
    agent: (name) => `agente ${name}`,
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

// CertificatePage is one certificate with every place it is in and what uses it.
export function CertificatePage() {
  const t = L()
  const { key } = useParams()
  const { data: c, error } = useQuery({ queryKey: ['certificate', key], queryFn: () => api.get<CertDetail>(`/certificates/${key}`) })
  if (error) return <Text c="red">{(error as Error).message}</Text>
  if (!c) return null
  return (
    <Stack>
      <Anchor component={Link} to="/certificates" size="sm">{t.back}</Anchor>
      <Group>
        <Title order={2} style={{ wordBreak: 'break-all' }}>{certName(c)}</Title>
        <CertBadges c={c} />
        {c.self_signed && <Badge variant="outline" color="gray">{t.selfSigned}</Badge>}
      </Group>
      <SimpleGrid cols={{ base: 1, lg: 2 }}>
        <Card withBorder>
          <Stack gap={6}>
            <Row label={t.expires}>{c.not_after ? `${fmtDate(c.not_after)} (${expiryText(c.not_after)})` : '—'}</Row>
            {c.not_before && <Row label={t.validFrom}>{fmtDate(c.not_before)}</Row>}
            <Row label={t.key}>{keyLabel(c)}</Row>
            <Row label={t.signature}>{c.signature_algorithm || '—'}</Row>
            <Row label={t.subject}>{c.subject || '—'}</Row>
            <Row label={t.issuer}>{c.issuer || '—'}</Row>
            {c.serial && <Row label={t.serial}><Code>{c.serial}</Code></Row>}
            <Row label={t.fingerprint}>{c.sha256 ? <Code>{c.sha256}</Code> : <Text size="sm" c="dimmed">{t.noFingerprint}</Text>}</Row>
            {c.first_seen_at && <Row label={t.firstSeen}>{fmtDate(c.first_seen_at)}</Row>}
          </Stack>
        </Card>
        <Card withBorder>
          <Text fw={600} mb="xs">{t.names(c.sans.length)}</Text>
          <Group gap={4}>
            {c.sans.map((n) => <Badge key={n} variant="outline" style={{ textTransform: 'none' }}>{n}</Badge>)}
          </Group>
          {c.used_by.length > 0 && (
            <>
              <Text fw={600} mt="md" mb="xs">{t.usedBy}</Text>
              <Stack gap={2}>
                {c.used_by.map((r) => (
                  <Anchor key={r.id} component={Link} to={`/resources/${r.id}`} size="sm">
                    {r.name} <Text span size="xs" c="dimmed">{providerLabel(r.provider)} · {r.provider_type}</Text>
                  </Anchor>
                ))}
              </Stack>
            </>
          )}
        </Card>
      </SimpleGrid>
      <Card withBorder>
        <Text fw={600} mb="xs">{t.locations(c.places.length)}</Text>
        <Table withTableBorder>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>{t.source}</Table.Th>
              <Table.Th>{t.resource}</Table.Th>
              <Table.Th>{t.where}</Table.Th>
              <Table.Th>{t.path}</Table.Th>
              <Table.Th>{t.seen}</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {c.places.map((p, i) => (
              <Table.Tr key={i}>
                <Table.Td>{certSourceLabel[p.source] ?? p.source}</Table.Td>
                <Table.Td>
                  {p.resource ? <Anchor component={Link} to={`/resources/${p.resource.id}`}>{p.resource.name}</Anchor> : <Text size="sm" c="dimmed">{t.unlinked}</Text>}
                  {p.agent && <Text size="xs" c="dimmed">{t.agent(p.agent.name)}</Text>}
                </Table.Td>
                <Table.Td style={{ wordBreak: 'break-all' }}>{p.where ? <Code>{p.where}</Code> : '—'}</Table.Td>
                <Table.Td>
                  {p.client ? (
                    <>
                      <Anchor component={Link} to={`/clients/${p.client.id}`} c="var(--cm-ink)">{p.client.name}</Anchor>
                      {p.project && <> › <Anchor component={Link} to={`/projects/${p.project.id}`} c="var(--cm-ink)">{p.project.name}</Anchor></>}
                      {p.account && <> › <Anchor component={Link} to={`/accounts/${p.account.id}`} c="var(--cm-ink)">{p.account.name}</Anchor></>}
                    </>
                  ) : '—'}
                </Table.Td>
                <Table.Td style={{ whiteSpace: 'nowrap' }}>{ago(p.last_seen_at)}</Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      </Card>
    </Stack>
  )
}
