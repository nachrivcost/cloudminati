import { Anchor, Button, Checkbox, Group, Stack, Table, Text, Title } from '@mantine/core'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, type Account } from '../api'
import { useIsAdmin } from '../auth'
import { AddAccountModal } from '../components/AddAccount'
import { ProjectSelect } from '../components/ProjectSelect'
import { notifyError, notifyOK } from '../components/errors'
import { fmtDate, providerLabel } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    assigned: (n: number) => `${n} accounts assigned; their first sync is queued`,
    title: 'Unassigned accounts',
    register: 'Register account without a project',
    hint: 'They are not synced and do not appear in searches until they are assigned to a project.',
    none: 'There are no unassigned accounts.',
    account: 'Account',
    provider: 'Provider',
    added: 'Added',
    assignTo: 'Assign the selected ones to',
    assign: 'Assign',
  },
  {
    assigned: (n) => `${n} cuentas asignadas; su primera sincronización está en cola`,
    title: 'Cuentas pendientes de asignar',
    register: 'Registrar cuenta sin proyecto',
    hint: 'No se sincronizan ni aparecen en las búsquedas hasta que se asignan a un proyecto.',
    none: 'No hay cuentas pendientes.',
    account: 'Cuenta',
    provider: 'Proveedor',
    added: 'Alta',
    assignTo: 'Asignar las seleccionadas a',
    assign: 'Asignar',
  },
)

// Pending accounts and their assignment in bulk.
export function PendingPage() {
  const t = L()
  const admin = useIsAdmin()
  const qc = useQueryClient()
  const { data = [] } = useQuery({ queryKey: ['pending'], queryFn: () => api.get<Account[]>('/accounts?status=pending') })
  const [selected, setSelected] = useState<number[]>([])
  const [project, setProject] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)
  const toggle = (id: number) => setSelected((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]))
  const assign = async () => {
    try {
      await api.post('/accounts/assign', { account_ids: selected, project_id: Number(project) })
      notifyOK(t.assigned(selected.length))
      setSelected([])
      qc.invalidateQueries({ queryKey: ['pending'] })
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack>
      <Group justify="space-between">
        <Title order={2}>{t.title}</Title>
        {admin && <Button onClick={() => setAdding(true)}>{t.register}</Button>}
      </Group>
      <Text size="sm" c="dimmed">{t.hint}</Text>
      {data.length === 0 ? (
        <Text c="dimmed">{t.none}</Text>
      ) : (
        <>
          <Table withTableBorder>
            <Table.Thead>
              <Table.Tr>
                <Table.Th w={40}>
                  <Checkbox
                    checked={selected.length === data.length}
                    indeterminate={selected.length > 0 && selected.length < data.length}
                    onChange={() => setSelected(selected.length === data.length ? [] : data.map((a) => a.id))}
                  />
                </Table.Th>
                <Table.Th>{t.account}</Table.Th>
                <Table.Th>{t.provider}</Table.Th>
                <Table.Th>{t.added}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {data.map((a) => (
                <Table.Tr key={a.id}>
                  <Table.Td>
                    <Checkbox checked={selected.includes(a.id)} onChange={() => toggle(a.id)} />
                  </Table.Td>
                  <Table.Td>
                    <Anchor component={Link} to={`/accounts/${a.id}`}>{a.name}</Anchor>
                    <Text size="xs" c="dimmed">{a.external_id}</Text>
                  </Table.Td>
                  <Table.Td>{providerLabel(a.provider)}</Table.Td>
                  <Table.Td>{fmtDate(a.created_at)}</Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
          <Group align="flex-end">
            <ProjectSelect label={t.assignTo} value={project} onChange={setProject} />
            <Button onClick={assign} disabled={!project || selected.length === 0}>
              {t.assign} {selected.length > 0 ? selected.length : ''}
            </Button>
          </Group>
        </>
      )}
      <AddAccountModal projectId={null} opened={adding} onClose={() => setAdding(false)} />
    </Stack>
  )
}
