import { ActionIcon, Alert, Button, Code, CopyButton, Group, Modal, Select, Stack, Table, Text, TextInput } from '@mantine/core'
import { IconCheck, IconCopy, IconTrash } from '@tabler/icons-react'
import { useEffect, useState } from 'react'
import { api } from '../api'
import { ago, fmtDate } from '../format'
import { messages } from '../i18n'
import { notifyError } from './errors'

type Token = { id: number; name: string; created_at: string; expires_at: string; last_used_at: string | null }

const L = messages(
  {
    title: 'AI agents (MCP)',
    intro: 'A personal token lets an AI agent query Cloudminati over MCP with your role, read-only. It opens only the MCP endpoint, never the web interface.',
    name: 'Name',
    namePlaceholder: 'e.g. Claude Code on my laptop',
    expires: 'Expires in',
    days: (n: number) => `${n} days`,
    create: 'Create token',
    copyToken: 'Copy the token now: it is not shown again.',
    copyTokenLabel: 'Copy token',
    endpoint: 'MCP endpoint (Streamable HTTP)',
    claudeCode: 'Claude Code',
    copyCommand: 'Copy command',
    other: 'Other clients: send the header Authorization: Bearer followed by the token.',
    done: 'Done',
    none: 'No tokens yet.',
    created: 'Created',
    expiresCol: 'Expires',
    used: 'Last used',
    revoke: 'Revoke',
  },
  {
    title: 'Agentes de IA (MCP)',
    intro: 'Un token personal permite que un agente de IA consulte Cloudminati por MCP con tu rol y en solo lectura. Solo abre el endpoint MCP, nunca la interfaz web.',
    name: 'Nombre',
    namePlaceholder: 'p. ej. Claude Code en mi portátil',
    expires: 'Caduca en',
    days: (n: number) => `${n} días`,
    create: 'Crear token',
    copyToken: 'Copia el token ahora: no se vuelve a mostrar.',
    copyTokenLabel: 'Copiar token',
    endpoint: 'Endpoint MCP (Streamable HTTP)',
    claudeCode: 'Claude Code',
    copyCommand: 'Copiar comando',
    other: 'Otros clientes: envía la cabecera Authorization: Bearer seguida del token.',
    done: 'Hecho',
    none: 'Todavía no hay tokens.',
    created: 'Creado',
    expiresCol: 'Caduca',
    used: 'Último uso',
    revoke: 'Revocar',
  },
)

function Copyable({ value, label, block }: { value: string; label: string; block?: boolean }) {
  return (
    <Group gap="xs" wrap="nowrap" align="flex-start">
      <Code block={block} style={{ flex: 1, wordBreak: 'break-all', whiteSpace: block ? 'pre-wrap' : undefined }}>{value}</Code>
      <CopyButton value={value}>
        {({ copied, copy }) => (
          <ActionIcon variant="subtle" onClick={copy} aria-label={label}>{copied ? <IconCheck size={16} /> : <IconCopy size={16} />}</ActionIcon>
        )}
      </CopyButton>
    </Group>
  )
}

export function APITokensModal({ opened, onClose }: { opened: boolean; onClose: () => void }) {
  const t = L()
  const [tokens, setTokens] = useState<Token[]>([])
  const [name, setName] = useState('')
  const [days, setDays] = useState('90')
  const [secret, setSecret] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const endpoint = `${window.location.origin}/mcp`

  const load = () => api.get<Token[]>('/auth/tokens').then(setTokens).catch(notifyError)
  useEffect(() => {
    if (opened) load()
  }, [opened])

  const create = async () => {
    setBusy(true)
    try {
      const tok = await api.post<Token & { token: string }>('/auth/tokens', { name, expires_in_days: Number(days) })
      setSecret(tok.token)
      setName('')
      load()
    } catch (e) {
      notifyError(e)
    } finally {
      setBusy(false)
    }
  }
  const revoke = async (id: number) => {
    try {
      await api.del(`/auth/tokens/${id}`)
      load()
    } catch (e) {
      notifyError(e)
    }
  }
  const close = () => {
    setSecret(null)
    onClose()
  }

  return (
    <Modal opened={opened} onClose={close} title={t.title} size="xl">
      {secret ? (
        <Stack>
          <Alert color="yellow" variant="light">{t.copyToken}</Alert>
          <Copyable value={secret} label={t.copyTokenLabel} />
          <Text size="sm" fw={550}>{t.endpoint}</Text>
          <Copyable value={endpoint} label={t.copyCommand} />
          <Text size="sm" fw={550}>{t.claudeCode}</Text>
          <Copyable block value={`claude mcp add --transport http cloudminati ${endpoint} --header "Authorization: Bearer ${secret}"`} label={t.copyCommand} />
          <Text size="xs" c="dimmed">{t.other}</Text>
          <Group justify="flex-end">
            <Button onClick={() => setSecret(null)}>{t.done}</Button>
          </Group>
        </Stack>
      ) : (
        <Stack>
          <Text size="sm">{t.intro}</Text>
          <Group align="flex-end">
            <TextInput label={t.name} placeholder={t.namePlaceholder} value={name} onChange={(e) => setName(e.currentTarget.value)} maxLength={100} style={{ flex: 1 }} />
            <Select
              label={t.expires}
              value={days}
              onChange={(v) => setDays(v ?? '90')}
              data={['30', '90', '365'].map((d) => ({ value: d, label: t.days(Number(d)) }))}
              w={140}
              allowDeselect={false}
            />
            <Button onClick={create} loading={busy} disabled={!name.trim()}>{t.create}</Button>
          </Group>
          {tokens.length === 0 ? (
            <Text size="sm" c="dimmed">{t.none}</Text>
          ) : (
            <Table>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t.name}</Table.Th>
                  <Table.Th>{t.created}</Table.Th>
                  <Table.Th>{t.expiresCol}</Table.Th>
                  <Table.Th>{t.used}</Table.Th>
                  <Table.Th />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {tokens.map((tok) => (
                  <Table.Tr key={tok.id}>
                    <Table.Td>{tok.name}</Table.Td>
                    <Table.Td>{fmtDate(tok.created_at)}</Table.Td>
                    <Table.Td>{fmtDate(tok.expires_at)}</Table.Td>
                    <Table.Td>{ago(tok.last_used_at)}</Table.Td>
                    <Table.Td>
                      <ActionIcon variant="subtle" color="red" onClick={() => revoke(tok.id)} aria-label={t.revoke}>
                        <IconTrash size={16} />
                      </ActionIcon>
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          )}
        </Stack>
      )}
    </Modal>
  )
}
