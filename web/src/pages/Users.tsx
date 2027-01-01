import { Badge, Button, Group, Modal, PasswordInput, Select, Stack, Switch, Table, TextInput, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type User } from '../api'
import { useAuth } from '../auth'
import { notifyError, notifyOK } from '../components/errors'
import { SSOSettings } from '../components/SSOSettings'
import { ago } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    sessionsClosed: 'Sessions signed out and MCP tokens revoked',
    title: 'Users',
    newUser: 'New user',
    name: 'Name',
    role: 'Role',
    active: 'Active',
    lastLogin: 'Last sign-in',
    you: 'you',
    admin: 'Administrator',
    user: 'User',
    roleByGroups: 'Set by their groups in the identity provider at each sign-in',
    closeSessions: 'Sign out sessions',
    initialPassword: 'Initial password',
    min: 'At least 12 characters',
    create: 'Create',
  },
  {
    sessionsClosed: 'Sesiones cerradas y tokens MCP revocados',
    title: 'Usuarios',
    newUser: 'Nuevo usuario',
    name: 'Nombre',
    role: 'Rol',
    active: 'Activo',
    lastLogin: 'Último acceso',
    you: 'tú',
    admin: 'Administrador',
    user: 'Usuario',
    roleByGroups: 'Lo deciden sus grupos en el proveedor de identidad en cada inicio de sesión',
    closeSessions: 'Cerrar sesiones',
    initialPassword: 'Contraseña inicial',
    min: 'Al menos 12 caracteres',
    create: 'Crear',
  },
)

export function UsersPage() {
  const t = L()
  const { user: me } = useAuth()
  const qc = useQueryClient()
  const { data = [] } = useQuery({ queryKey: ['users'], queryFn: () => api.get<User[]>('/users') })
  const [opened, { open, close }] = useDisclosure()
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [role, setRole] = useState<string | null>('user')
  const [password, setPassword] = useState('')
  const reload = () => qc.invalidateQueries({ queryKey: ['users'] })
  const create = async () => {
    try {
      await api.post('/users', { email, display_name: name, role, password })
      setEmail('')
      setName('')
      setPassword('')
      close()
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const update = async (id: number, body: Record<string, unknown>) => {
    try {
      await api.patch(`/users/${id}`, body)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const revoke = async (id: number) => {
    try {
      await api.del(`/users/${id}/sessions`)
      notifyOK(t.sessionsClosed)
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack>
      <Group justify="space-between">
        <Title order={2}>{t.title}</Title>
        <Button onClick={open}>{t.newUser}</Button>
      </Group>
      <Table withTableBorder>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Email</Table.Th>
            <Table.Th>{t.name}</Table.Th>
            <Table.Th>{t.role}</Table.Th>
            <Table.Th>{t.active}</Table.Th>
            <Table.Th>{t.lastLogin}</Table.Th>
            <Table.Th />
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {data.map((u) => (
            <Table.Tr key={u.id}>
              <Table.Td>
                {u.email} {u.id === me?.id && <Badge size="xs">{t.you}</Badge>}{' '}
                {u.auth_source === 'oidc' && (
                  <Badge size="xs" variant="light" color="gray">
                    SSO
                  </Badge>
                )}
              </Table.Td>
              <Table.Td>{u.display_name}</Table.Td>
              <Table.Td>
                <Select
                  size="xs"
                  w={150}
                  data={[
                    { value: 'admin', label: t.admin },
                    { value: 'user', label: t.user },
                  ]}
                  value={u.role}
                  onChange={(v) => v && update(u.id, { role: v })}
                  allowDeselect={false}
                  disabled={u.auth_source === 'oidc'}
                  title={u.auth_source === 'oidc' ? t.roleByGroups : undefined}
                />
              </Table.Td>
              <Table.Td>
                <Switch checked={!u.disabled} onChange={(e) => update(u.id, { disabled: !e.currentTarget.checked })} />
              </Table.Td>
              <Table.Td>{ago(u.last_login_at)}</Table.Td>
              <Table.Td>
                <Button size="xs" variant="subtle" onClick={() => revoke(u.id)}>{t.closeSessions}</Button>
              </Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
      <SSOSettings />
      <Modal opened={opened} onClose={close} title={t.newUser}>
        <Stack>
          <TextInput label="Email" type="email" value={email} onChange={(e) => setEmail(e.currentTarget.value)} />
          <TextInput label={t.name} value={name} onChange={(e) => setName(e.currentTarget.value)} />
          <Select
            label={t.role}
            data={[
              { value: 'user', label: t.user },
              { value: 'admin', label: t.admin },
            ]}
            value={role}
            onChange={setRole}
          />
          <PasswordInput label={t.initialPassword} description={t.min} value={password} onChange={(e) => setPassword(e.currentTarget.value)} />
          <Button onClick={create} disabled={!email || password.length < 12}>{t.create}</Button>
        </Stack>
      </Modal>
    </Stack>
  )
}
