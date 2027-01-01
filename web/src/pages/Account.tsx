import {
  Alert, Anchor, Button, Card, Code, CopyButton, Group, List, Select, SimpleGrid, Stack, Table, Text,
} from '@mantine/core'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { IconCheck, IconExternalLink, IconRefresh, IconX } from '@tabler/icons-react'
import { useEffect, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router'
import { api, type Account, type AccountMove, type Connection, type NormalizedType, type Overview as OverviewData, type SyncRun, type Validation } from '../api'
import { useIsAdmin } from '../auth'
import { Overview } from '../components/Overview'
import { TypeLabel } from '../components/TypeLabel'
import { PageHeader } from '../components/PageHeader'
import { ProjectSelect } from '../components/ProjectSelect'
import { notifyError, notifyOK } from '../components/errors'
import { fmtDate, providerLabel, statusLabel, typeSingular } from '../format'
import { CustomAttributes } from '../components/CustomAttributes'
import { Notes } from '../components/Notes'
import { messages } from '../i18n'

const L = messages(
  {
    accessOK: 'Read access works',
    identity: 'Identity:',
    noAccess: 'The instance does not have full read access',
    someFailed: 'Some checks failed.',
    createRole: 'Create the read-only role in the account',
    trustedPrincipal: 'Trusted principal:',
    role: 'Role:',
    createWithCFN: 'Create the role with CloudFormation',
    downloadTemplate: 'Download template',
    outdatedTitle: "The account's role is outdated",
    outdatedNoPermission: 'It has no permission for',
    outdatedBody: ': that data is not refreshed, but the sync does not count as failed.',
    outdatedAWS: 'Update the role stack (or the StackSet) with the current template.',
    outdatedGCP: 'Add the missing permissions to the Cloudminati role (gcp-role module in deploy/onboarding).',
    queued: 'Queued',
    trigger: 'Trigger',
    status: 'Status',
    scopes: 'Scopes',
    changes: 'Changes',
    triggers: { manual: 'manual', scheduled: 'scheduled', first: 'first' } as Record<string, string>,
    roleMissing: (list: string) => `role lacks permission for ${list}`,
    failedScopes: (n: number) => ` (${n} with errors)`,
    syncQueued: 'Sync queued',
    assigned: 'Account assigned',
    validate: 'Validate access',
    syncNow: 'Sync now',
    settings: 'Settings',
    regions: 'Regions',
    defaultRole: "The connection's default role.",
    roleLabel: 'Role',
    copied: 'copied',
    copy: 'copy',
    move: 'Move to another project',
    assign: 'Assign to a project',
    connection: 'Connection',
    onlyConnection: "The provider's only one",
    enable: 'Enable',
    disable: 'Disable',
    remove: 'Delete account',
    syncs: 'Syncs',
    noneYet: 'None yet.',
    history: 'Project history',
    from: 'From',
    to: 'to',
    assignedTo: 'Assigned to ',
    noProject: 'no project',
    system: 'system',
    resources: 'Resources',
    allTypes: 'All types',
    filterType: 'Filter by type',
    name: 'Name',
    type: 'Type',
    region: 'Region',
    first100: 'Showing the first 100; use search to filter.',
  },
  {
    accessOK: 'Acceso de lectura correcto',
    identity: 'Identidad:',
    noAccess: 'La instancia no tiene acceso de lectura completo',
    someFailed: 'Algunas comprobaciones han fallado.',
    createRole: 'Crear el rol de solo lectura en la cuenta',
    trustedPrincipal: 'Principal de confianza:',
    role: 'Rol:',
    createWithCFN: 'Crear el rol con CloudFormation',
    downloadTemplate: 'Descargar plantilla',
    outdatedTitle: 'El rol de la cuenta está desactualizado',
    outdatedNoPermission: 'No tiene permiso para',
    outdatedBody: ': esos datos no se actualizan, pero la sincronización no se da por fallida.',
    outdatedAWS: 'Actualiza la pila del rol (o el StackSet) con la plantilla actual.',
    outdatedGCP: 'Añade los permisos que faltan al rol de Cloudminati (módulo gcp-role de deploy/onboarding).',
    queued: 'Encolada',
    trigger: 'Origen',
    status: 'Estado',
    scopes: 'Ámbitos',
    changes: 'Cambios',
    triggers: { manual: 'manual', scheduled: 'programada', first: 'primera' },
    roleMissing: (list) => `rol sin permiso para ${list}`,
    failedScopes: (n) => ` (${n} con error)`,
    syncQueued: 'Sincronización en cola',
    assigned: 'Cuenta asignada',
    validate: 'Validar acceso',
    syncNow: 'Sincronizar ahora',
    settings: 'Configuración',
    regions: 'Regiones',
    defaultRole: 'Rol por defecto de la conexión.',
    roleLabel: 'Rol',
    copied: 'copiado',
    copy: 'copiar',
    move: 'Mover a otro proyecto',
    assign: 'Asignar a un proyecto',
    connection: 'Conexión',
    onlyConnection: 'La única del proveedor',
    enable: 'Activar',
    disable: 'Desactivar',
    remove: 'Eliminar cuenta',
    syncs: 'Sincronizaciones',
    noneYet: 'Ninguna todavía.',
    history: 'Historial de proyectos',
    from: 'De',
    to: 'a',
    assignedTo: 'Asignada a ',
    noProject: 'ningún proyecto',
    system: 'sistema',
    resources: 'Recursos',
    allTypes: 'Todos los tipos',
    filterType: 'Filtrar por tipo',
    name: 'Nombre',
    type: 'Tipo',
    region: 'Región',
    first100: 'Se muestran los 100 primeros; usa la búsqueda para filtrar.',
  },
)

type ResourceRow = { id: number; name: string; native_id: string; provider_type: string; normalized_type: string; region: string; state: string }

function ValidationReport({ v }: { v: Validation }) {
  const t = L()
  return (
    <Stack gap="xs">
      {v.ok ? (
        <Alert color="green" icon={<IconCheck />} title={t.accessOK}>
          {v.identity && (
            <>
              {t.identity} <Code>{v.identity}</Code>
            </>
          )}
        </Alert>
      ) : (
        <Alert color="red" icon={<IconX />} title={t.noAccess}>
          {v.error ?? t.someFailed}
        </Alert>
      )}
      {v.services.length > 0 && (
        <Table>
          <Table.Tbody>
            {v.services.map((s) => (
              <Table.Tr key={s.service}>
                <Table.Td w={160}>
                  {s.ok ? <IconCheck size={14} color="green" /> : <IconX size={14} color="red" />} {s.service}
                </Table.Td>
                <Table.Td>
                  <Text size="xs" c="dimmed">{s.error}</Text>
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
      {v.onboarding && (
        <Card withBorder>
          <Text fw={600} mb="xs">{t.createRole}</Text>
          <List size="sm" spacing={4}>
            <List.Item>
              ExternalId: <Code>{v.onboarding.external_id}</Code>
            </List.Item>
            <List.Item>
              {t.trustedPrincipal} <Code>{v.onboarding.trusted_principal_arn || '—'}</Code>
            </List.Item>
            <List.Item>
              {t.role} <Code>{v.onboarding.role_name}</Code>
            </List.Item>
          </List>
          <Group mt="sm">
            {v.onboarding.quick_create_url && (
              <Button component="a" href={v.onboarding.quick_create_url} target="_blank" rel="noreferrer" rightSection={<IconExternalLink size={14} />}>
                {t.createWithCFN}
              </Button>
            )}
            <Button component="a" variant="default" href="/api/aws/role-template">
              {t.downloadTemplate}
            </Button>
          </Group>
          {v.onboarding.problems.map((p) => (
            <Text key={p} size="xs" c="orange" mt={4}>{p}</Text>
          ))}
        </Card>
      )}
    </Stack>
  )
}

const pillClass: Record<string, string> = { completed: 'ok', active: 'ok', partial: 'warn', queued: 'muted', running: 'muted', error: 'bad', no_access: 'bad' }

// OutdatedRole tells that the role lacks the permissions of newer collectors: their data is kept
// but no longer refreshed, and the sync does not count as failed.
function OutdatedRole({ provider, collectors }: { provider: string; collectors: string[] }) {
  const t = L()
  return (
    <Alert color="yellow" title={t.outdatedTitle}>
      <Text size="sm">
        {t.outdatedNoPermission} {collectors.map((c, i) => <span key={c}>{i > 0 && ', '}<Code>{c}</Code></span>)}
        {t.outdatedBody}{' '}
        {provider === 'aws' ? t.outdatedAWS : t.outdatedGCP}
      </Text>
    </Alert>
  )
}

function RunsTable({ runs }: { runs: SyncRun[] }) {
  const t = L()
  return (
    <div className="cm-table-wrap">
      <table className="cm-table">
        <thead>
          <tr>
            <th>{t.queued}</th>
            <th>{t.trigger}</th>
            <th>{t.status}</th>
            <th className="num">{t.scopes}</th>
            <th className="num">{t.changes}</th>
          </tr>
        </thead>
        <tbody>
          {runs.map((r) => (
            <tr key={r.id}>
              <td>{fmtDate(r.queued_at)}</td>
              <td>{t.triggers[r.trigger] ?? r.trigger}</td>
              <td>
                <span className={`cm-pill ${pillClass[r.status] ?? 'muted'}`}>{statusLabel(r.status)}</span>
                {r.error_summary && <small>{r.error_summary}</small>}
                {r.stats.missing_permission && <small>{t.roleMissing(r.stats.missing_permission.join(', '))}</small>}
              </td>
              <td className="num">
                {r.stats.scopes ?? 0}
                {r.stats.failed ? t.failedScopes(r.stats.failed) : ''}
              </td>
              <td className="num">
                +{r.stats.created ?? 0} ~{r.stats.updated ?? 0} −{r.stats.deleted ?? 0}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function AccountPage() {
  const t = L()
  const { id } = useParams()
  const { state } = useLocation()
  const admin = useIsAdmin()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { data: acc } = useQuery({ queryKey: ['account', id], queryFn: () => api.get<Account>(`/accounts/${id}`) })
  const { data: overview } = useQuery({ queryKey: ['overview', 'account', id], queryFn: () => api.get<OverviewData>(`/accounts/${id}/overview`) })
  const { data: runs = [] } = useQuery({
    queryKey: ['runs', id],
    queryFn: () => api.get<SyncRun[]>(`/accounts/${id}/syncs`),
    refetchInterval: (q) => (q.state.data?.some((r) => r.status === 'queued' || r.status === 'running') ? 2000 : false),
  })
  const { data: moves = [] } = useQuery({ queryKey: ['moves', id], queryFn: () => api.get<AccountMove[]>(`/accounts/${id}/moves`) })
  const { data: conns = [] } = useQuery({ queryKey: ['connections'], queryFn: () => api.get<Connection[]>('/connections'), enabled: admin })
  const { data: types = [] } = useQuery({ queryKey: ['types'], queryFn: () => api.get<NormalizedType[]>('/types') })
  const [type, setType] = useState<string | null>(null)
  const { data: resources } = useQuery({
    queryKey: ['account-resources', id, type],
    queryFn: () => api.get<{ resources: ResourceRow[]; after: number }>(`/accounts/${id}/resources${type ? `?type=${type}` : ''}`),
  })
  const [validation, setValidation] = useState<Validation | null>(null)
  const [validating, setValidating] = useState(false)
  const active = runs.some((r) => r.status === 'queued' || r.status === 'running')

  const validate = async () => {
    setValidating(true)
    try {
      setValidation(await api.post<Validation>(`/accounts/${id}/validate`))
    } catch (e) {
      notifyError(e)
    } finally {
      setValidating(false)
    }
  }
  useEffect(() => {
    if (state?.validate) validate()
  }, [id]) // eslint-disable-line react-hooks/exhaustive-deps

  // Refresh the account and its resources when a run finishes.
  const finished = runs[0]?.finished_at
  useEffect(() => {
    qc.invalidateQueries({ queryKey: ['account', id] })
    qc.invalidateQueries({ queryKey: ['account-resources', id] })
    qc.invalidateQueries({ queryKey: ['overview'] })
  }, [finished, id, qc])

  if (!acc) return null
  const reload = () => qc.invalidateQueries({ queryKey: ['account', id] })
  const sync = async () => {
    try {
      await api.post(`/accounts/${id}/sync`)
      notifyOK(t.syncQueued)
      qc.invalidateQueries({ queryKey: ['runs', id] })
    } catch (e) {
      notifyError(e)
    }
  }
  const patch = async (body: Record<string, unknown>) => {
    try {
      await api.patch(`/accounts/${id}`, body)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const assign = async (project: string | null) => {
    if (!project) return
    try {
      await api.post(`/accounts/${id}/assign`, { project_id: Number(project) })
      notifyOK(t.assigned)
      reload()
      qc.invalidateQueries({ queryKey: ['runs', id] })
      qc.invalidateQueries({ queryKey: ['moves', id] })
    } catch (e) {
      notifyError(e)
    }
  }
  const remove = async () => {
    try {
      await api.del(`/accounts/${id}`)
      navigate('/clients')
    } catch (e) {
      notifyError(e)
    }
  }
  const labels = Object.fromEntries(types.map((ty) => [ty.id, typeSingular(ty.id)]))
  return (
    <Stack gap="lg">
      <PageHeader
        path={overview?.path}
        title={acc.name}
        subtitle={`${providerLabel(acc.provider)} · ${acc.external_id}`}
        actions={
          <>
            <Button variant="default" onClick={validate} loading={validating}>
              {t.validate}
            </Button>
            <Button leftSection={<IconRefresh size={16} />} onClick={sync} loading={active} disabled={acc.status === 'pending' || acc.status === 'disabled'}>
              {t.syncNow}
            </Button>
          </>
        }
      />
      {(() => {
        const last = runs.find((r) => r.finished_at)
        return last?.stats.missing_permission ? <OutdatedRole provider={acc.provider} collectors={last.stats.missing_permission} /> : null
      })()}
      {overview && acc.project_id && <Overview d={overview} />}
      <CustomAttributes level="account" id={acc.id} />
      <Notes level="account" id={acc.id} />
      <section className="cm-panel">
        <h2 className="cm-panel-title">{t.settings}</h2>
        <SimpleGrid cols={{ base: 1, md: 2 }} spacing="lg">
          <div>
            {!acc.project_id && (
              <div className="cm-list-row">
                <span>{t.status}</span>
                <span className={`cm-pill ${pillClass[acc.status] ?? 'muted'}`}>{statusLabel(acc.status)}</span>
              </div>
            )}
            {!acc.project_id && (
              <div className="cm-list-row" style={{ alignItems: 'flex-start' }}>
                <span>{t.regions}</span>
                <span style={{ textAlign: 'right' }}>{acc.enabled_regions.join(', ') || '—'}</span>
              </div>
            )}
            {!acc.role_arn && acc.project_id && <p className="cm-empty">{t.defaultRole}</p>}
            {acc.role_arn && (
              <div className="cm-list-row">
                <span>{t.roleLabel}</span>
                <span style={{ minWidth: 0, display: 'flex', gap: 8, alignItems: 'center' }}>
                  <Code style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{acc.role_arn}</Code>
                  <CopyButton value={acc.role_arn}>{({ copy, copied }) => <Anchor size="xs" onClick={copy}>{copied ? t.copied : t.copy}</Anchor>}</CopyButton>
                </span>
              </div>
            )}
          </div>
          <Stack gap="xs">
            <ProjectSelect
              label={acc.project_id ? t.move : t.assign}
              value={acc.project_id ? String(acc.project_id) : null}
              onChange={assign}
            />
            {admin && (
              <>
                <Select
                  label={t.connection}
                  data={conns.filter((c) => c.provider === acc.provider).map((c) => ({ value: String(c.id), label: c.name }))}
                  value={acc.connection_id ? String(acc.connection_id) : null}
                  onChange={(v) => patch({ connection_id: v ? Number(v) : 0 })}
                  placeholder={t.onlyConnection}
                  clearable
                />
                <Group gap="xs">
                  {acc.status === 'disabled' ? (
                    <Button size="xs" variant="light" onClick={() => patch({ enabled: true })}>{t.enable}</Button>
                  ) : (
                    acc.status !== 'pending' && <Button size="xs" variant="default" onClick={() => patch({ enabled: false })}>{t.disable}</Button>
                  )}
                  <Button size="xs" variant="subtle" color="red" onClick={remove}>{t.remove}</Button>
                </Group>
              </>
            )}
          </Stack>
        </SimpleGrid>
      </section>
      {validation && <ValidationReport v={validation} />}
      <section className="cm-panel">
        <h2 className="cm-panel-title">{t.syncs}</h2>
        {runs.length > 0 ? <RunsTable runs={runs} /> : <p className="cm-empty">{t.noneYet}</p>}
      </section>
      {moves.length > 0 && (
        <section className="cm-panel">
          <h2 className="cm-panel-title">{t.history}</h2>
          {moves.map((m, i) => (
            <div className="cm-list-row" key={i}>
              <span>
                {m.from_project ? <>{t.from} <strong>{m.from_project}</strong> {t.to} </> : t.assignedTo}
                <strong>{m.to_project ?? t.noProject}</strong>
              </span>
              <Text size="sm" c="dimmed">{fmtDate(m.moved_at)} · {m.moved_by ?? t.system}</Text>
            </div>
          ))}
        </section>
      )}
      <section className="cm-panel">
        <Group justify="space-between" mb="sm">
          <h2 className="cm-panel-title" style={{ margin: 0 }}>{t.resources}</h2>
          <Select
            placeholder={t.allTypes}
            data={types.filter((ty) => ty.native_types.length > 0).map((ty) => ({ value: ty.id, label: typeSingular(ty.id) }))}
            value={type}
            onChange={setType}
            clearable
            aria-label={t.filterType}
          />
        </Group>
        <div className="cm-table-wrap">
          <table className="cm-table">
            <thead>
              <tr>
                <th>{t.name}</th>
                <th>{t.type}</th>
                <th>{t.region}</th>
                <th>{t.status}</th>
              </tr>
            </thead>
            <tbody>
              {(resources?.resources ?? []).map((r) => (
                <tr key={r.id}>
                  <td>
                    <Anchor component={Link} to={`/resources/${r.id}`} fw={550}>{r.name || r.native_id}</Anchor>
                    <small>{r.native_id}</small>
                  </td>
                  <td>
                    <TypeLabel type={r.normalized_type} label={labels[r.normalized_type] ?? r.normalized_type} />
                  </td>
                  <td>{r.region}</td>
                  <td>{r.state}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
      {resources && resources.after > 0 && <Text size="sm" c="dimmed">{t.first100}</Text>}
    </Stack>
  )
}
