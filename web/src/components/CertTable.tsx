import { Anchor, Badge, Group, Table, Text } from '@mantine/core'
import { Link } from 'react-router'
import type { CertEntry } from '../api'
import { certName, certSourceLabel, certStatusColor, certStatusLabel, expiryText, keyLabel, weakLabel } from '../certs'
import { fmtDate } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    certificate: 'Certificate',
    expires: 'Expires',
    status: 'Status',
    keySig: 'Key and signature',
    locations: 'Locations',
    clients: 'Clients',
    moreNames: (n: number) => (n === 1 ? '+1 name' : `+${n} names`),
    noFingerprint: 'no fingerprint (cert-manager without secret)',
    unlinked: 'not linked',
  },
  {
    certificate: 'Certificado',
    expires: 'Caduca',
    status: 'Estado',
    keySig: 'Clave y firma',
    locations: 'Ubicaciones',
    clients: 'Clientes',
    moreNames: (n) => `+${n} nombres`,
    noFingerprint: 'sin huella (cert-manager sin secreto)',
    unlinked: 'sin asociar',
  },
)

export function CertBadges({ c }: { c: Pick<CertEntry, 'status' | 'weak'> }) {
  return (
    <Group gap={4} wrap="wrap">
      {c.status && <Badge size="sm" variant="light" color={certStatusColor[c.status]}>{certStatusLabel[c.status]}</Badge>}
      {(c.weak ?? []).map((w) => (
        <Badge key={w} size="sm" variant="light" color="red">{weakLabel[w] ?? w}</Badge>
      ))}
    </Group>
  )
}

// CertTable lists certificates, one row per fingerprint, linking to their detail.
export function CertTable({ entries, showClients = true }: { entries: CertEntry[]; showClients?: boolean }) {
  const t = L()
  return (
    <Table striped highlightOnHover withTableBorder>
      <Table.Thead>
        <Table.Tr>
          <Table.Th>{t.certificate}</Table.Th>
          <Table.Th>{t.expires}</Table.Th>
          <Table.Th>{t.status}</Table.Th>
          <Table.Th>{t.keySig}</Table.Th>
          <Table.Th>{t.locations}</Table.Th>
          {showClients && <Table.Th>{t.clients}</Table.Th>}
        </Table.Tr>
      </Table.Thead>
      <Table.Tbody>
        {entries.map((c) => (
          <Table.Tr key={c.key}>
            <Table.Td style={{ wordBreak: 'break-all' }}>
              <Anchor component={Link} to={`/certificates/${c.key}`} fw={600}>{certName(c)}</Anchor>
              {c.sans.length > 1 && <Text size="xs" c="dimmed">{t.moreNames(c.sans.length - 1)}</Text>}
              <Text size="xs" c="dimmed">{c.issuer ? c.issuer.replace(/^CN=/, '') : c.sha256 ? '' : t.noFingerprint}</Text>
            </Table.Td>
            <Table.Td style={{ whiteSpace: 'nowrap' }}>
              {c.not_after ? fmtDate(c.not_after) : '—'}
              <Text size="xs" c="dimmed">{expiryText(c.not_after)}</Text>
            </Table.Td>
            <Table.Td><CertBadges c={c} /></Table.Td>
            <Table.Td style={{ whiteSpace: 'nowrap' }}>
              {keyLabel(c)}
              <Text size="xs" c="dimmed">{c.signature_algorithm || '—'}</Text>
            </Table.Td>
            <Table.Td>
              {c.locations}
              <Text size="xs" c="dimmed">{c.sources.map((s) => certSourceLabel[s] ?? s).join(', ')}</Text>
            </Table.Td>
            {showClients && <Table.Td>{c.clients.length > 0 ? c.clients.join(', ') : <Text size="sm" c="dimmed">{t.unlinked}</Text>}</Table.Td>}
          </Table.Tr>
        ))}
      </Table.Tbody>
    </Table>
  )
}
