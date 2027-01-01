import { Alert, Badge, Button, Code, Group, Modal, Select, Stack, Table, Text, TextInput, Title, Tooltip } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type Connection, type DiscoverySource, type Onboarding } from '../api'
import { ago, fmtDate } from '../format'
import { messages } from '../i18n'
import { notifyError, notifyOK } from './errors'

// Discovery kinds per provider, with what the external id is.
const L = messages(
  {
    awsOrg: 'AWS organization',
    awsIDLabel: 'Management or delegated administrator account',
    awsIDHint: '12 digits. Its role needs organizations:ListAccounts (template parameter OrganizationDiscovery=true).',
    syntheticOrg: 'Synthetic organization',
    syntheticIDLabel: 'Identifier',
    syntheticIDHint: 'Any value: the synthetic provider returns all its accounts.',
    notRunYet: 'Not run yet',
    errorAgo: (when: string) => `Error ${when}`,
    found: (n: number | null, when: string) => `${n === 1 ? '1 account' : `${n ?? ''} accounts`}, ${when}`,
    created: 'Source created: the first discovery starts in a few seconds',
    queued: 'Discovery queued',
    trailCleared: 'Its accounts read LookupEvents again',
    trailSaved: 'Its accounts will read the trail from the next audit',
    title: 'Account discovery',
    newSource: 'New source',
    intro:
      'The accounts of each organization are read every 6 hours. New ones appear in Pending so you can assign them to a project; those that leave the organization are flagged without deleting their data.',
    roleTitle: 'Role in the organization accounts',
    roleBefore:
      'Every discovered account needs the read-only role. Deploy it to all of them, including those created later, with the StackSet from the management account (enter the id of the root, r-xxxx, or of the OUs):',
    openCFN: 'open in CloudFormation',
    or: 'or',
    downloadTemplate: 'download the template',
    roleAfter: '. The StackSet does not cover the management account: use the single-account template.',
    name: 'Name',
    source: 'Source',
    connection: 'Connection',
    audit: 'Audit',
    lastDiscovery: 'Last discovery',
    next: 'Next',
    trailS3: 'Trail in S3',
    discoverNow: 'Discover now',
    remove: 'Delete',
    newSourceTitle: 'New discovery source',
    namePlaceholder: "Client's organization",
    needAWS: 'Create an AWS connection first.',
    create: 'Create',
    trailTitle: 'Organization trail in S3',
    trailIntro:
      "If the organization has an organization trail, its accounts can read their audit from its files in S3 instead of LookupEvents. The bucket is read with the Cloudminati role of the account that hosts it (log archive), deployed with the OrgTrailBucket parameter of the template or the StackSet.",
    logsPath: 'Logs path',
    logsPathHint: 'Up to the organization id, as in the S3 console.',
    bucketAccount: 'Bucket account',
    bucketAccountHint: '12 digits: the log archive account.',
    backToLookup: 'Back to LookupEvents',
    save: 'Save',
  },
  {
    awsOrg: 'Organización AWS',
    awsIDLabel: 'Cuenta de gestión o administradora delegada',
    awsIDHint: '12 dígitos. Su rol necesita organizations:ListAccounts (parámetro OrganizationDiscovery=true de la plantilla).',
    syntheticOrg: 'Organización sintética',
    syntheticIDLabel: 'Identificador',
    syntheticIDHint: 'Cualquier valor: el proveedor sintético devuelve todas sus cuentas.',
    notRunYet: 'Aún no se ha ejecutado',
    errorAgo: (when) => `Error ${when}`,
    found: (n, when) => `${n ?? ''} cuentas, ${when}`,
    created: 'Origen creado: el primer descubrimiento empieza en unos segundos',
    queued: 'Descubrimiento en cola',
    trailCleared: 'Sus cuentas vuelven a leer LookupEvents',
    trailSaved: 'Sus cuentas leerán el trail desde la próxima auditoría',
    title: 'Descubrimiento de cuentas',
    newSource: 'Nuevo origen',
    intro:
      'Cada 6 horas se leen las cuentas de cada organización. Las nuevas aparecen en Pendientes para asignarlas a un proyecto; las que salen de la organización se marcan sin borrar sus datos.',
    roleTitle: 'Rol en las cuentas de la organización',
    roleBefore:
      'Cada cuenta descubierta necesita el rol de solo lectura. Despliégalo en todas, también en las que se creen después, con el StackSet desde la cuenta de gestión (indica el id de la raíz, r-xxxx, o de las OUs):',
    openCFN: 'abrir en CloudFormation',
    or: 'o',
    downloadTemplate: 'descargar la plantilla',
    roleAfter: '. La cuenta de gestión no la cubre el StackSet: usa la plantilla individual.',
    name: 'Nombre',
    source: 'Origen',
    connection: 'Conexión',
    audit: 'Auditoría',
    lastDiscovery: 'Último descubrimiento',
    next: 'Próximo',
    trailS3: 'Trail en S3',
    discoverNow: 'Descubrir ahora',
    remove: 'Eliminar',
    newSourceTitle: 'Nuevo origen de descubrimiento',
    namePlaceholder: 'Organización del cliente',
    needAWS: 'Crea antes una conexión AWS.',
    create: 'Crear',
    trailTitle: 'Trail de organización en S3',
    trailIntro:
      'Si la organización tiene un trail de organización, sus cuentas pueden leer la auditoría de sus ficheros en S3 en lugar de LookupEvents. El bucket se lee con el rol de Cloudminati de la cuenta que lo aloja (log archive), desplegado con el parámetro OrgTrailBucket de la plantilla o del StackSet.',
    logsPath: 'Ruta de los logs',
    logsPathHint: 'Hasta el id de la organización, como en la consola de S3.',
    bucketAccount: 'Cuenta del bucket',
    bucketAccountHint: '12 dígitos: la cuenta de log archive.',
    backToLookup: 'Volver a LookupEvents',
    save: 'Guardar',
  },
)

const kinds = (): Record<string, { kind: string; label: string; idLabel: string; idHint: string }> => {
  const t = L()
  return {
    aws: { kind: 'aws_org', label: t.awsOrg, idLabel: t.awsIDLabel, idHint: t.awsIDHint },
    synthetic: { kind: 'synthetic_org', label: t.syntheticOrg, idLabel: t.syntheticIDLabel, idHint: t.syntheticIDHint },
  }
}

const kindLabel = (k: string) => Object.values(kinds()).find((x) => x.kind === k)?.label ?? k

function LastRun({ s }: { s: DiscoverySource }) {
  const t = L()
  if (!s.last_run_at) return <Text size="sm" c="dimmed">{t.notRunYet}</Text>
  if (s.last_status === 'failed')
    return (
      <Tooltip label={s.last_error} multiline w={420}>
        <Badge color="red" variant="light">{t.errorAgo(ago(s.last_run_at))}</Badge>
      </Tooltip>
    )
  return (
    <Text size="sm">
      {t.found(s.last_found, ago(s.last_run_at))}
    </Text>
  )
}

export function DiscoverySources({ connections }: { connections: Connection[] }) {
  const qc = useQueryClient()
  const t = L()
  const allKinds = kinds()
  const { data = [] } = useQuery({
    queryKey: ['discovery-sources'],
    queryFn: () => api.get<DiscoverySource[]>('/discovery-sources'),
    refetchInterval: 10_000,
  })
  const awsSource = data.find((s) => s.provider === 'aws')
  const { data: onboarding } = useQuery({
    queryKey: ['aws-onboarding', awsSource?.connection_id],
    queryFn: () => api.get<Onboarding>(`/aws/onboarding?connection_id=${awsSource?.connection_id}`),
    enabled: !!awsSource,
  })
  const [opened, { open, close }] = useDisclosure()
  const usable = connections.filter((c) => allKinds[c.provider])
  const [connID, setConnID] = useState<string | null>(null)
  const [externalID, setExternalID] = useState('')
  const [name, setName] = useState('')
  const conn = usable.find((c) => String(c.id) === connID)
  const kind = conn ? allKinds[conn.provider] : undefined
  const reload = () => {
    void qc.invalidateQueries({ queryKey: ['discovery-sources'] })
    void qc.invalidateQueries({ queryKey: ['accounts'] })
  }

  const create = async () => {
    if (!conn || !kind) return
    try {
      await api.post('/discovery-sources', { kind: kind.kind, external_id: externalID, name, connection_id: conn.id })
      setExternalID('')
      setName('')
      close()
      reload()
      notifyOK(t.created)
    } catch (e) {
      notifyError(e)
    }
  }
  const run = async (id: number) => {
    try {
      await api.post(`/discovery-sources/${id}/run`)
      notifyOK(t.queued)
      setTimeout(reload, 3000)
    } catch (e) {
      notifyError(e)
    }
  }
  const remove = async (id: number) => {
    try {
      await api.del(`/discovery-sources/${id}`)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const [trailOf, setTrailOf] = useState<DiscoverySource | null>(null)
  const [trailURI, setTrailURI] = useState('')
  const [trailAccount, setTrailAccount] = useState('')
  const editTrail = (s: DiscoverySource) => {
    setTrailOf(s)
    setTrailURI(s.trail_uri ?? '')
    setTrailAccount(s.trail_account_id ?? '')
  }
  const saveTrail = async (clear: boolean) => {
    if (!trailOf) return
    try {
      await api.put(`/discovery-sources/${trailOf.id}/trail`, clear ? {} : { trail_uri: trailURI, trail_account_id: trailAccount })
      setTrailOf(null)
      reload()
      notifyOK(clear ? t.trailCleared : t.trailSaved)
    } catch (e) {
      notifyError(e)
    }
  }
  const connName = (id: number) => connections.find((c) => c.id === id)?.name ?? `#${id}`

  return (
    <Stack>
      <Group justify="space-between">
        <Title order={3}>{t.title}</Title>
        <Button variant="light" onClick={open} disabled={usable.length === 0}>{t.newSource}</Button>
      </Group>
      <Text size="sm" c="dimmed">
        {t.intro}
      </Text>
      {awsSource && (
        <Alert variant="light" title={t.roleTitle}>
          {t.roleBefore}{' '}
          {onboarding?.stackset_quick_create_url && (
            <>
              <a href={onboarding.stackset_quick_create_url} target="_blank" rel="noreferrer">{t.openCFN}</a> {t.or}{' '}
            </>
          )}
          <a href="/api/aws/stackset-template">{t.downloadTemplate}</a>
          {t.roleAfter}
        </Alert>
      )}
      {data.length > 0 && (
        <Table withTableBorder>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>{t.name}</Table.Th>
              <Table.Th>{t.source}</Table.Th>
              <Table.Th>{t.connection}</Table.Th>
              <Table.Th>{t.audit}</Table.Th>
              <Table.Th>{t.lastDiscovery}</Table.Th>
              <Table.Th>{t.next}</Table.Th>
              <Table.Th />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {data.map((s) => (
              <Table.Tr key={s.id}>
                <Table.Td>{s.name}</Table.Td>
                <Table.Td>
                  {kindLabel(s.kind)} <Code>{s.external_id}</Code>
                </Table.Td>
                <Table.Td>{connName(s.connection_id)}</Table.Td>
                <Table.Td>
                  {s.trail_uri ? (
                    <Tooltip label={s.trail_uri}>
                      <Badge variant="light">{t.trailS3}</Badge>
                    </Tooltip>
                  ) : s.provider === 'aws' ? (
                    <Text size="sm">LookupEvents</Text>
                  ) : null}
                </Table.Td>
                <Table.Td>
                  <LastRun s={s} />
                </Table.Td>
                <Table.Td>{fmtDate(s.next_run_at)}</Table.Td>
                <Table.Td>
                  <Group gap="xs" justify="flex-end">
                    <Button size="xs" variant="subtle" onClick={() => run(s.id)}>{t.discoverNow}</Button>
                    {s.kind === 'aws_org' && (
                      <Button size="xs" variant="subtle" onClick={() => editTrail(s)}>Trail</Button>
                    )}
                    <Button size="xs" variant="subtle" color="red" onClick={() => remove(s.id)}>{t.remove}</Button>
                  </Group>
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
      <Modal opened={opened} onClose={close} title={t.newSourceTitle} size="lg">
        <Stack>
          <Select
            label={t.connection}
            data={usable.map((c) => ({ value: String(c.id), label: `${c.name} (${allKinds[c.provider].label})` }))}
            value={connID}
            onChange={setConnID}
          />
          {kind && (
            <>
              <TextInput label={kind.idLabel} description={kind.idHint} value={externalID} onChange={(e) => setExternalID(e.currentTarget.value)} />
              <TextInput label={t.name} placeholder={externalID || t.namePlaceholder} value={name} onChange={(e) => setName(e.currentTarget.value)} />
            </>
          )}
          {usable.length === 0 && <Alert color="yellow">{t.needAWS}</Alert>}
          <Button onClick={create} disabled={!kind || !externalID.trim()}>{t.create}</Button>
        </Stack>
      </Modal>
      <Modal opened={!!trailOf} onClose={() => setTrailOf(null)} title={t.trailTitle} size="lg">
        <Stack>
          <Text size="sm">
            {t.trailIntro}
          </Text>
          <TextInput
            label={t.logsPath}
            description={t.logsPathHint}
            placeholder="s3://aws-controltower-logs-111122223333-eu-west-1/o-abcdefghij/AWSLogs/o-abcdefghij"
            value={trailURI}
            onChange={(e) => setTrailURI(e.currentTarget.value)}
          />
          <TextInput
            label={t.bucketAccount}
            description={t.bucketAccountHint}
            value={trailAccount}
            onChange={(e) => setTrailAccount(e.currentTarget.value)}
          />
          <Group justify="space-between">
            <Button variant="subtle" color="red" onClick={() => saveTrail(true)} disabled={!trailOf?.trail_uri}>{t.backToLookup}</Button>
            <Button onClick={() => saveTrail(false)} disabled={!trailURI.trim() || !trailAccount.trim()}>{t.save}</Button>
          </Group>
        </Stack>
      </Modal>
    </Stack>
  )
}
