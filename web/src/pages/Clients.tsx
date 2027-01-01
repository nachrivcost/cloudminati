import { Anchor, Button, Group, Modal, Stack, Table, TextInput, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, type Client } from '../api'
import { useIsAdmin } from '../auth'
import { notifyError } from '../components/errors'
import { fmtDate } from '../format'
import { messages } from '../i18n'

const L = messages(
  { title: 'Clients', add: 'New client', name: 'Name', added: 'Added', create: 'Create' },
  { title: 'Clientes', add: 'Nuevo cliente', name: 'Nombre', added: 'Alta', create: 'Crear' },
)

export function ClientsPage() {
  const t = L()
  const admin = useIsAdmin()
  const qc = useQueryClient()
  const { data = [] } = useQuery({ queryKey: ['clients'], queryFn: () => api.get<Client[]>('/clients') })
  const [opened, { open, close }] = useDisclosure()
  const [name, setName] = useState('')
  const create = async () => {
    try {
      await api.post('/clients', { name })
      setName('')
      close()
      qc.invalidateQueries({ queryKey: ['clients'] })
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack>
      <Group justify="space-between">
        <Title order={2}>{t.title}</Title>
        {admin && <Button onClick={open}>{t.add}</Button>}
      </Group>
      <Table striped highlightOnHover withTableBorder>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>{t.name}</Table.Th>
            <Table.Th>{t.added}</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {data.map((c) => (
            <Table.Tr key={c.id}>
              <Table.Td>
                <Anchor component={Link} to={`/clients/${c.id}`}>{c.name}</Anchor>
              </Table.Td>
              <Table.Td>{fmtDate(c.created_at)}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
      <Modal opened={opened} onClose={close} title={t.add}>
        <Stack>
          <TextInput label={t.name} value={name} onChange={(e) => setName(e.currentTarget.value)} data-autofocus />
          <Button onClick={create} disabled={!name.trim()}>{t.create}</Button>
        </Stack>
      </Modal>
    </Stack>
  )
}
