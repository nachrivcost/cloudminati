import { Button, Group, Modal, PasswordInput, Stack, Table, Text, TextInput, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type RegistryCredential } from '../api'
import { fmtDate } from '../format'
import { messages } from '../i18n'
import { notifyError, notifyOK } from './errors'

const L = messages(
  {
    saved: 'Credential saved',
    deleted: (host: string) => `Credential for ${host} deleted`,
    title: 'Image registries',
    intro:
      'To analyze images from private third-party registries (Harbor, GitLab…) or avoid Docker Hub download limits. ECR and Artifact Registry of linked accounts use their role and need nothing here.',
    add: 'Add credential',
    empty: 'No credentials: third-party images are downloaded anonymously.',
    user: 'User',
    added: 'Added',
    remove: 'Delete',
    modalTitle: 'Registry credential',
    hostHint: 'Host name, e.g. docker.io or harbor.acme.com',
    password: 'Password or token',
    passwordHint: 'Stored encrypted and never shown again',
    save: 'Save',
  },
  {
    saved: 'Credencial guardada',
    deleted: (host) => `Credencial de ${host} borrada`,
    title: 'Registries de imágenes',
    intro:
      'Para analizar imágenes de registries privados de terceros (Harbor, GitLab…) o evitar los límites de descarga de Docker Hub. ECR y Artifact Registry de las cuentas vinculadas usan su rol y no necesitan nada aquí.',
    add: 'Añadir credencial',
    empty: 'Sin credenciales: las imágenes de terceros se descargan de forma anónima.',
    user: 'Usuario',
    added: 'Añadida',
    remove: 'Borrar',
    modalTitle: 'Credencial de registry',
    hostHint: 'Nombre del host, p. ej. docker.io o harbor.acme.com',
    password: 'Contraseña o token',
    passwordHint: 'Se guarda cifrada y no se vuelve a mostrar',
    save: 'Guardar',
  },
)

// RegistryCredentials manages the logins of third-party registries. ECR and
// Artifact Registry of linked accounts use the account's role and need nothing here.
export function RegistryCredentials() {
  const qc = useQueryClient()
  const t = L()
  const { data = [] } = useQuery({ queryKey: ['registry-credentials'], queryFn: () => api.get<RegistryCredential[]>('/registry-credentials') })
  const [opened, { open, close }] = useDisclosure()
  const [host, setHost] = useState('')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const reload = () => qc.invalidateQueries({ queryKey: ['registry-credentials'] })
  const create = async () => {
    try {
      await api.post('/registry-credentials', { host, username, password })
      setHost('')
      setUsername('')
      setPassword('')
      close()
      notifyOK(t.saved)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const remove = async (c: RegistryCredential) => {
    try {
      await api.del(`/registry-credentials/${c.id}`)
      notifyOK(t.deleted(c.host))
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack>
      <Group justify="space-between">
        <div>
          <Title order={3}>{t.title}</Title>
          <Text size="sm" c="dimmed">
            {t.intro}
          </Text>
        </div>
        <Button variant="light" onClick={open}>{t.add}</Button>
      </Group>
      {data.length === 0 ? (
        <Text size="sm" c="dimmed">{t.empty}</Text>
      ) : (
        <Table withTableBorder>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Registry</Table.Th>
              <Table.Th>{t.user}</Table.Th>
              <Table.Th>{t.added}</Table.Th>
              <Table.Th />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {data.map((c) => (
              <Table.Tr key={c.id}>
                <Table.Td ff="monospace">{c.host}</Table.Td>
                <Table.Td>{c.username}</Table.Td>
                <Table.Td>{fmtDate(c.created_at)}</Table.Td>
                <Table.Td>
                  <Button size="xs" variant="subtle" color="red" onClick={() => remove(c)}>{t.remove}</Button>
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
      <Modal opened={opened} onClose={close} title={t.modalTitle}>
        <Stack>
          <TextInput label="Registry" description={t.hostHint} value={host} onChange={(e) => setHost(e.currentTarget.value)} />
          <TextInput label={t.user} value={username} onChange={(e) => setUsername(e.currentTarget.value)} />
          <PasswordInput label={t.password} description={t.passwordHint} value={password} onChange={(e) => setPassword(e.currentTarget.value)} />
          <Button onClick={create} disabled={!host || !username || !password}>{t.save}</Button>
        </Stack>
      </Modal>
    </Stack>
  )
}
