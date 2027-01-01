import { Button, Modal, Select, Stack, Text, TextInput } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { api, type Account, type Connection } from '../api'
import { providerLabel } from '../format'
import { messages } from '../i18n'
import { notifyError } from './errors'

const L = messages(
  {
    idLabel: { aws: 'AWS account ID', gcp: 'GCP project ID' } as Record<string, string>,
    idPlaceholder: { aws: '123456789012', gcp: 'my-project-123' } as Record<string, string>,
    title: 'Link cloud account',
    provider: 'Provider',
    identifier: 'Identifier',
    name: 'Name',
    nameHint: 'Optional; defaults to the identifier',
    roleARN: 'Role ARN',
    roleHint: 'Optional; defaults to arn:aws:iam::<account>:role/<connection role>',
    connection: 'Connection',
    oneConn: 'If the provider has only one connection, that one is used',
    manyConns: 'There are several connections: choose one',
    noConns: 'There are no connections for this provider. Create one in Connections to be able to sync.',
    submit: 'Link and validate',
  },
  {
    idLabel: { aws: 'ID de cuenta AWS', gcp: 'ID del proyecto GCP' },
    idPlaceholder: { aws: '123456789012', gcp: 'mi-proyecto-123' },
    title: 'Vincular cuenta cloud',
    provider: 'Proveedor',
    identifier: 'Identificador',
    name: 'Nombre',
    nameHint: 'Opcional; por defecto, el identificador',
    roleARN: 'ARN del rol',
    roleHint: 'Opcional; por defecto arn:aws:iam::<cuenta>:role/<rol de la conexión>',
    connection: 'Conexión',
    oneConn: 'Si hay una sola conexión del proveedor, se usa esa',
    manyConns: 'Hay varias conexiones: elige una',
    noConns: 'No hay conexiones de este proveedor. Créala en Conexiones para poder sincronizar.',
    submit: 'Vincular y validar',
  },
)

type Props = { projectId: number | null; opened: boolean; onClose: () => void }

// Manual account registration; the account page then validates the access.
export function AddAccountModal({ projectId, opened, onClose }: Props) {
  const t = L()
  const navigate = useNavigate()
  const { data: providers = [] } = useQuery({ queryKey: ['providers'], queryFn: () => api.get<{ id: string; name: string }[]>('/providers') })
  const { data: conns = [] } = useQuery({ queryKey: ['connections'], queryFn: () => api.get<Connection[]>('/connections') })
  const [provider, setProvider] = useState<string | null>('aws')
  const [externalID, setExternalID] = useState('')
  const [name, setName] = useState('')
  const [roleARN, setRoleARN] = useState('')
  const [conn, setConn] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const own = conns.filter((c) => c.provider === provider)
  const submit = async () => {
    setBusy(true)
    try {
      const acc = await api.post<Account>('/accounts', {
        provider,
        external_id: externalID,
        name,
        project_id: projectId,
        role_arn: provider === 'aws' && roleARN ? roleARN : null,
        connection_id: conn ? Number(conn) : null,
      })
      onClose()
      navigate(`/accounts/${acc.id}`, { state: { validate: true } })
    } catch (e) {
      notifyError(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal opened={opened} onClose={onClose} title={t.title}>
      <Stack>
        <Select label={t.provider} data={providers.map((p) => ({ value: p.id, label: providerLabel(p.id) }))} value={provider} onChange={setProvider} />
        <TextInput
          label={t.idLabel[provider ?? ''] ?? t.identifier}
          placeholder={t.idPlaceholder[provider ?? ''] ?? ''}
          value={externalID}
          onChange={(e) => setExternalID(e.currentTarget.value)}
          required
        />
        <TextInput label={t.name} description={t.nameHint} value={name} onChange={(e) => setName(e.currentTarget.value)} />
        {provider === 'aws' && (
          <TextInput
            label={t.roleARN}
            description={t.roleHint}
            value={roleARN}
            onChange={(e) => setRoleARN(e.currentTarget.value)}
          />
        )}
        <Select
          label={t.connection}
          description={own.length <= 1 ? t.oneConn : t.manyConns}
          data={own.map((c) => ({ value: String(c.id), label: c.name }))}
          value={conn}
          onChange={setConn}
          clearable
        />
        {own.length === 0 && (
          <Text size="sm" c="orange">
            {t.noConns}
          </Text>
        )}
        <Button onClick={submit} loading={busy} disabled={!externalID.trim() || !provider}>
          {t.submit}
        </Button>
      </Stack>
    </Modal>
  )
}
