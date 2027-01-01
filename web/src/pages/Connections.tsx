import { Alert, Badge, Button, Card, Code, FileButton, Group, Modal, PasswordInput, SegmentedControl, Stack, Table, Text, Textarea, TextInput, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Fragment, useState } from 'react'
import { api, type Connection, type Onboarding } from '../api'
import { DiscoverySources } from '../components/DiscoverySources'
import { RegistryCredentials } from '../components/RegistryCredentials'
import { notifyError, notifyOK } from '../components/errors'
import { fmtDate, providerLabel } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    modeLabel: {
      ambient: 'Environment identity',
      access_key: 'Encrypted access key',
      sa_key: 'Encrypted service account key',
      wif_config: 'Workload Identity Federation',
    } as Record<string, string>,
    gettingToken: 'Getting a token with the credential…',
    authenticatedAs: 'Authenticated as',
    grantRole: '. Grant this identity the read-only role on the organization or folder.',
    authFailed: (err: string | undefined) => `Could not authenticate: ${err}`,
    saKeyFile: 'Service account JSON key',
    wifFile: 'Credential configuration file (external_account)',
    loadFile: 'Load file',
    saKeyHint: 'Encrypted in the database and never shown again. Only the service_account type is accepted.',
    wifHint: 'Only Google endpoints and file, url or AWS token sources are accepted; executables are rejected.',
    queryingHub: 'Querying the hub identity…',
    trustedPrincipal: 'Trusted principal:',
    rolePerAccount: 'Role in each account:',
    invalidJSON: 'The file is not valid JSON',
    credentialReplaced: 'Credential replaced',
    newKeyID: 'New access key id',
    newSecret: 'New secret access key',
    keyReplaced: 'Key replaced',
    title: 'Cloud connections',
    newAWS: 'New AWS connection',
    newGCP: 'New GCP connection',
    introBefore: 'Each client account has a read-only role that the instance assumes with its hub identity. This instance\'s ExternalId is',
    introDownload: '. Download the',
    introTemplate: 'CloudFormation template for the role',
    introAfter: 'or use the link shown when you validate an account.',
    name: 'Name',
    provider: 'Provider',
    credential: 'Credential',
    role: 'Role',
    created: 'Created',
    hubIdentity: 'Hub identity',
    rotateKey: 'Rotate key',
    replaceCredential: 'Replace credential',
    remove: 'Delete',
    ambient: 'Environment identity',
    saKey: 'Service account key',
    gcpAmbientHint:
      'Uses Google application default credentials: the VM service account or Workload Identity on GKE, or the GOOGLE_APPLICATION_CREDENTIALS file in the container. It stores no secret.',
    create: 'Create',
    awsAmbient: 'Environment identity (recommended on AWS)',
    awsAccessKey: 'Access key of a hub IAM user',
    awsAmbientHint:
      'Uses the standard SDK chain: EC2 instance role, ECS task role, IRSA or Pod Identity on EKS, or the AWS_* variables in the container. It stores no secret.',
    secretHint: 'Encrypted in the database and never shown again',
    iamUserNeeds: (role: string) => `The IAM user only needs sts:AssumeRole on arn:aws:iam::*:role/${role}.`,
    roleName: 'Role name in each account',
    replaceTitle: (name: string) => `Replace the credential of ${name}`,
    replace: 'Replace',
  },
  {
    modeLabel: {
      ambient: 'Identidad del entorno',
      access_key: 'Access key cifrada',
      sa_key: 'Clave de service account cifrada',
      wif_config: 'Workload Identity Federation',
    },
    gettingToken: 'Obteniendo un token con la credencial…',
    authenticatedAs: 'Autenticada como',
    grantRole: '. Concede a esta identidad el rol de solo lectura en la organización o carpeta.',
    authFailed: (err) => `No se pudo autenticar: ${err}`,
    saKeyFile: 'Clave JSON de la service account',
    wifFile: 'Fichero de configuración de credenciales (external_account)',
    loadFile: 'Cargar fichero',
    saKeyHint: 'Se cifra en la base de datos y nunca se vuelve a mostrar. Solo se acepta el tipo service_account.',
    wifHint: 'Solo se aceptan los endpoints de Google y orígenes de token file, url o AWS; los ejecutables se rechazan.',
    queryingHub: 'Consultando la identidad hub…',
    trustedPrincipal: 'Principal de confianza:',
    rolePerAccount: 'Rol en cada cuenta:',
    invalidJSON: 'El fichero no es un JSON válido',
    credentialReplaced: 'Credencial sustituida',
    newKeyID: 'Nuevo access key id',
    newSecret: 'Nuevo secret access key',
    keyReplaced: 'Clave sustituida',
    title: 'Conexiones cloud',
    newAWS: 'Nueva conexión AWS',
    newGCP: 'Nueva conexión GCP',
    introBefore: 'Cada cuenta de cliente tiene un rol de solo lectura que la instancia asume con su identidad hub. El ExternalId de esta instancia es',
    introDownload: '. Descarga la',
    introTemplate: 'plantilla CloudFormation del rol',
    introAfter: 'o usa el enlace que aparece al validar una cuenta.',
    name: 'Nombre',
    provider: 'Proveedor',
    credential: 'Credencial',
    role: 'Rol',
    created: 'Alta',
    hubIdentity: 'Identidad hub',
    rotateKey: 'Rotar clave',
    replaceCredential: 'Sustituir credencial',
    remove: 'Eliminar',
    ambient: 'Identidad del entorno',
    saKey: 'Clave de service account',
    gcpAmbientHint:
      'Usa las credenciales por defecto de Google: la service account de la VM o Workload Identity en GKE, o el fichero de GOOGLE_APPLICATION_CREDENTIALS del contenedor. No guarda ningún secreto.',
    create: 'Crear',
    awsAmbient: 'Identidad del entorno (recomendada en AWS)',
    awsAccessKey: 'Access key de un usuario IAM hub',
    awsAmbientHint:
      'Usa la cadena estándar del SDK: rol de la instancia EC2, rol de tarea de ECS, IRSA o Pod Identity en EKS, o las variables AWS_* del contenedor. No guarda ningún secreto.',
    secretHint: 'Se cifra en la base de datos y nunca se vuelve a mostrar',
    iamUserNeeds: (role) => `El usuario IAM solo necesita sts:AssumeRole sobre arn:aws:iam::*:role/${role}.`,
    roleName: 'Nombre del rol en cada cuenta',
    replaceTitle: (name) => `Sustituir la credencial de ${name}`,
    replace: 'Sustituir',
  },
)

function HubIdentity({ connectionId }: { connectionId: number }) {
  const { data, isFetching } = useQuery({
    queryKey: ['identity', connectionId],
    queryFn: () => api.get<{ principal?: string; error?: string }>(`/connections/${connectionId}/identity`),
  })
  const t = L()
  if (isFetching && !data) return <Text size="sm">{t.gettingToken}</Text>
  if (!data) return null
  return data.principal ? (
    <Text size="sm">
      {t.authenticatedAs} <Code>{data.principal}</Code>{t.grantRole}
    </Text>
  ) : (
    <Text size="sm" c="orange">{t.authFailed(data.error)}</Text>
  )
}

// readJSONFile loads a key or configuration file chosen by the user into the form.
const readJSONFile = (f: File | null, set: (v: string) => void) => {
  if (f) void f.text().then(set)
}

function GcpCredentialInput({ mode, value, onChange }: { mode: string; value: string; onChange: (v: string) => void }) {
  const t = L()
  return (
    <Stack gap="xs">
      <Group justify="space-between">
        <Text size="sm" fw={500}>
          {mode === 'sa_key' ? t.saKeyFile : t.wifFile}
        </Text>
        <FileButton onChange={(f) => readJSONFile(f, onChange)} accept="application/json,.json">
          {(props) => (
            <Button size="xs" variant="light" {...props}>
              {t.loadFile}
            </Button>
          )}
        </FileButton>
      </Group>
      <Textarea
        autosize
        minRows={4}
        maxRows={10}
        value={value}
        onChange={(e) => onChange(e.currentTarget.value)}
        styles={{ input: { fontFamily: 'var(--mantine-font-family-monospace)', fontSize: 12 } }}
        description={
          mode === 'sa_key'
            ? t.saKeyHint
            : t.wifHint
        }
      />
    </Stack>
  )
}

function OnboardingCard({ connectionId }: { connectionId: number }) {
  const { data, isFetching } = useQuery({
    queryKey: ['onboarding', connectionId],
    queryFn: () => api.get<Onboarding>(`/aws/onboarding?connection_id=${connectionId}`),
  })
  const t = L()
  if (isFetching && !data) return <Text size="sm">{t.queryingHub}</Text>
  if (!data) return null
  return (
    <Stack gap={4}>
      <Text size="sm">
        {t.trustedPrincipal} <Code>{data.trusted_principal_arn || '—'}</Code>
      </Text>
      <Text size="sm">
        {t.rolePerAccount} <Code>{data.role_name}</Code>
      </Text>
      {data.problems.map((p) => (
        <Text key={p} size="xs" c="orange">{p}</Text>
      ))}
    </Stack>
  )
}

export function ConnectionsPage() {
  const qc = useQueryClient()
  const { data = [] } = useQuery({ queryKey: ['connections'], queryFn: () => api.get<Connection[]>('/connections') })
  const { data: ext } = useQuery({ queryKey: ['external-id'], queryFn: () => api.get<{ external_id: string }>('/aws/external-id') })
  const [opened, { open, close }] = useDisclosure()
  const [prov, setProv] = useState<'aws' | 'gcp'>('aws')
  const [gcpJSON, setGcpJSON] = useState('')
  const [replacing, setReplacing] = useState<Connection | null>(null)
  const [name, setName] = useState('hub')
  const [mode, setMode] = useState('ambient')
  const [keyID, setKeyID] = useState('')
  const [secret, setSecret] = useState('')
  const [role, setRole] = useState('CloudminatiReadOnly')
  const [shown, setShown] = useState<number | null>(null)
  const reload = () => qc.invalidateQueries({ queryKey: ['connections'] })
  const t = L()

  const openFor = (p: 'aws' | 'gcp') => {
    setProv(p)
    setMode('ambient')
    open()
  }
  const parsedJSON = () => {
    try {
      return JSON.parse(gcpJSON)
    } catch {
      throw new Error(t.invalidJSON)
    }
  }
  const create = async () => {
    try {
      await api.post('/connections', {
        provider: prov,
        name,
        credential_mode: mode,
        credential: mode === 'access_key' ? { access_key_id: keyID, secret_access_key: secret } : mode === 'ambient' ? null : parsedJSON(),
        default_role_name: prov === 'aws' ? role : null,
      })
      setSecret('')
      setGcpJSON('')
      close()
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const replace = async () => {
    if (!replacing) return
    try {
      await api.patch(`/connections/${replacing.id}`, { credential: parsedJSON() })
      setGcpJSON('')
      setReplacing(null)
      qc.invalidateQueries({ queryKey: ['identity', replacing.id] })
      notifyOK(t.credentialReplaced)
    } catch (e) {
      notifyError(e)
    }
  }
  const remove = async (id: number) => {
    try {
      await api.del(`/connections/${id}`)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const rotate = async (id: number) => {
    const k = window.prompt(t.newKeyID)
    const s = k && window.prompt(t.newSecret)
    if (!k || !s) return
    try {
      await api.patch(`/connections/${id}`, { credential: { access_key_id: k, secret_access_key: s } })
      notifyOK(t.keyReplaced)
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack>
      <Group justify="space-between">
        <Title order={2}>{t.title}</Title>
        <Group gap="xs">
          <Button onClick={() => openFor('aws')}>{t.newAWS}</Button>
          <Button variant="light" onClick={() => openFor('gcp')}>{t.newGCP}</Button>
        </Group>
      </Group>
      <Card withBorder>
        <Text size="sm">
          {t.introBefore} <Code>{ext?.external_id}</Code>
          {t.introDownload} <a href="/api/aws/role-template">{t.introTemplate}</a> {t.introAfter}
        </Text>
      </Card>
      <Table withTableBorder>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>{t.name}</Table.Th>
            <Table.Th>{t.provider}</Table.Th>
            <Table.Th>{t.credential}</Table.Th>
            <Table.Th>{t.role}</Table.Th>
            <Table.Th>{t.created}</Table.Th>
            <Table.Th />
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {data.map((c) => (
            <Fragment key={c.id}>
              <Table.Tr>
                <Table.Td>{c.name}</Table.Td>
                <Table.Td>{providerLabel(c.provider)}</Table.Td>
                <Table.Td>
                  <Badge variant="light">{t.modeLabel[c.credential_mode] ?? c.credential_mode}</Badge>
                </Table.Td>
                <Table.Td>{c.default_role_name ?? '—'}</Table.Td>
                <Table.Td>{fmtDate(c.created_at)}</Table.Td>
                <Table.Td>
                  <Group gap="xs" justify="flex-end">
                    <Button size="xs" variant="subtle" onClick={() => setShown(shown === c.id ? null : c.id)}>
                      {t.hubIdentity}
                    </Button>
                    {c.credential_mode === 'access_key' && (
                      <Button size="xs" variant="subtle" onClick={() => rotate(c.id)}>{t.rotateKey}</Button>
                    )}
                    {(c.credential_mode === 'sa_key' || c.credential_mode === 'wif_config') && (
                      <Button size="xs" variant="subtle" onClick={() => setReplacing(c)}>{t.replaceCredential}</Button>
                    )}
                    <Button size="xs" variant="subtle" color="red" onClick={() => remove(c.id)}>{t.remove}</Button>
                  </Group>
                </Table.Td>
              </Table.Tr>
              {shown === c.id && (
                <Table.Tr>
                  <Table.Td colSpan={6}>
                    {c.provider === 'aws' ? <OnboardingCard connectionId={c.id} /> : <HubIdentity connectionId={c.id} />}
                  </Table.Td>
                </Table.Tr>
              )}
            </Fragment>
          ))}
        </Table.Tbody>
      </Table>
      <DiscoverySources connections={data} />
      <RegistryCredentials />
      <Modal opened={opened} onClose={close} title={prov === 'aws' ? t.newAWS : t.newGCP} size="lg">
        {prov === 'gcp' ? (
          <Stack>
            <TextInput label={t.name} value={name} onChange={(e) => setName(e.currentTarget.value)} />
            <SegmentedControl
              value={mode}
              onChange={setMode}
              data={[
                { value: 'ambient', label: t.ambient },
                { value: 'sa_key', label: t.saKey },
                { value: 'wif_config', label: 'Workload Identity Federation' },
              ]}
            />
            {mode === 'ambient' ? (
              <Alert color="blue">
                {t.gcpAmbientHint}
              </Alert>
            ) : (
              <GcpCredentialInput mode={mode} value={gcpJSON} onChange={setGcpJSON} />
            )}
            <Button onClick={create} disabled={!name || (mode !== 'ambient' && !gcpJSON)}>{t.create}</Button>
          </Stack>
        ) : (
        <Stack>
          <TextInput label={t.name} value={name} onChange={(e) => setName(e.currentTarget.value)} />
          <SegmentedControl
            value={mode}
            onChange={setMode}
            data={[
              { value: 'ambient', label: t.awsAmbient },
              { value: 'access_key', label: t.awsAccessKey },
            ]}
          />
          {mode === 'ambient' ? (
            <Alert color="blue">
              {t.awsAmbientHint}
            </Alert>
          ) : (
            <>
              <TextInput label="Access key id" value={keyID} onChange={(e) => setKeyID(e.currentTarget.value)} />
              <PasswordInput
                label="Secret access key"
                description={t.secretHint}
                value={secret}
                onChange={(e) => setSecret(e.currentTarget.value)}
              />
              <Text size="xs" c="dimmed">{t.iamUserNeeds(role)}</Text>
            </>
          )}
          <TextInput label={t.roleName} value={role} onChange={(e) => setRole(e.currentTarget.value)} />
          <Button onClick={create} disabled={!name || (mode === 'access_key' && (!keyID || !secret))}>{t.create}</Button>
        </Stack>
        )}
      </Modal>
      <Modal opened={replacing !== null} onClose={() => setReplacing(null)} title={t.replaceTitle(replacing?.name ?? '')} size="lg">
        <Stack>
          <GcpCredentialInput mode={replacing?.credential_mode ?? 'sa_key'} value={gcpJSON} onChange={setGcpJSON} />
          <Button onClick={replace} disabled={!gcpJSON}>{t.replace}</Button>
        </Stack>
      </Modal>
    </Stack>
  )
}
