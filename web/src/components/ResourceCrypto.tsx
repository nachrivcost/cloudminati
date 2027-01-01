import { Badge, Card, Group, Stack, Table, Text } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { api, type CryptoMatch } from '../api'
import { algorithmLabel, cryptoText, protocolsLabel, weakLabel } from '../crypto'
import { messages } from '../i18n'

const L = messages(
  {
    title: 'Cryptography',
    key: 'Key',
    algorithm: 'Algorithm',
    usage: 'Usage',
    listener: 'Listener',
    policy: 'Policy',
    versions: 'Versions',
    ciphers: 'Cipher suites',
    defaultPolicy: 'default policy',
  },
  {
    title: 'Criptografía',
    key: 'Clave',
    algorithm: 'Algoritmo',
    usage: 'Uso',
    listener: 'Listener',
    policy: 'Política',
    versions: 'Versiones',
    ciphers: 'Suites de cifrado',
    defaultPolicy: 'política por defecto',
  },
)

function Quantum({ m }: { m: CryptoMatch }) {
  const c = cryptoText()
  if (m.quantum_vulnerable === undefined) return null
  return m.quantum_vulnerable
    ? <Badge size="xs" variant="light" color="orange">{c.quantumVulnerable}</Badge>
    : <Badge size="xs" variant="light" color="teal">{c.quantumSafe}</Badge>
}

export function TLSBadges({ m }: { m: CryptoMatch }) {
  const c = cryptoText()
  return (
    <>
      {m.pq_key_exchange ? <Badge size="xs" variant="light" color="teal">{c.pq}</Badge> : <Badge size="xs" variant="light" color="gray">{c.noPQ}</Badge>}
      {(m.weak ?? []).length > 0 && <Badge size="xs" variant="light" color="red" title={weakLabel(m)}>{c.weak}: {weakLabel(m)}</Badge>}
    </>
  )
}

function Ciphers({ m }: { m: CryptoMatch }) {
  const weak = new Set(m.weak_ciphers ?? [])
  return (
    <Text size="xs" ff="monospace" style={{ lineHeight: 1.6 }}>
      {(m.ciphers ?? []).map((name, i) => (
        <span key={name} style={weak.has(name) ? { color: 'var(--cm-bad)', fontWeight: 600 } : undefined}>
          {i > 0 && ' '}
          {name}
        </span>
      ))}
    </Text>
  )
}

// ResourceCrypto shows the key of a KMS resource or the TLS listeners of a load balancer or CDN.
export function ResourceCrypto({ id }: { id: number }) {
  const t = L()
  const c = cryptoText()
  const { data } = useQuery({ queryKey: ['resource-crypto', id], queryFn: () => api.get<{ entries: CryptoMatch[] }>(`/resources/${id}/crypto`) })
  const entries = data?.entries ?? []
  if (entries.length === 0) return null
  const keys = entries.filter((e) => e.kind === 'key')
  const tls = entries.filter((e) => e.kind === 'tls')
  return (
    <Card withBorder>
      <Text fw={600} mb="xs">{t.title}</Text>
      <Stack gap="md">
        {keys.map((k, i) => (
          <Group key={i} gap="xs">
            <Text size="sm" ff="monospace">{algorithmLabel(k)}</Text>
            {k.usage && <Text size="sm" c="dimmed">· {c.usage[k.usage] ?? k.usage}</Text>}
            {k.managed_by && <Text size="sm" c="dimmed">· {c.managed[k.managed_by]}</Text>}
            <Quantum m={k} />
          </Group>
        ))}
        {tls.length > 0 && (
          <Table verticalSpacing={6}>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t.listener}</Table.Th>
                <Table.Th>{t.policy}</Table.Th>
                <Table.Th>{t.versions}</Table.Th>
                <Table.Th>{t.ciphers}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {tls.map((m, i) => (
                <Table.Tr key={i}>
                  <Table.Td><Text size="sm" ff="monospace">{m.name}</Text></Table.Td>
                  <Table.Td>
                    <Text size="sm">{m.policy === 'default' ? t.defaultPolicy : m.policy}</Text>
                    <Group gap={4} mt={4}><TLSBadges m={m} /></Group>
                  </Table.Td>
                  <Table.Td><Text size="sm">{protocolsLabel(m.protocols)}</Text></Table.Td>
                  <Table.Td><Ciphers m={m} /></Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        )}
      </Stack>
    </Card>
  )
}
