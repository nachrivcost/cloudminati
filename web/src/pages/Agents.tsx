import { ActionIcon, Alert, Autocomplete, Badge, Button, Card, Code, CopyButton, Group, Modal, NumberInput, SegmentedControl, Select, Stack, Table, Text, TextInput, Title, Tooltip } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { IconCheck, IconCopy } from '@tabler/icons-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, type Agent, type AgentState, type Client, type SearchPage } from '../api'
import { notifyError, notifyOK } from '../components/errors'
import { ago, fmtDate } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    stateLabel: { never: 'No reports', active: 'Active', stale: 'Stale', revoked: 'Revoked' } as Record<AgentState, string>,
    endpoint: '<agent-endpoint>',
    version: '<version>',
    linkedTo: (name: string, res: string | null | undefined) => `${name} linked to ${res}`,
    stillUnlinked: (name: string, note: string) => `${name} is still unlinked: ${note}`,
    noMatches: 'no matches',
    title: 'Agents',
    intro: 'Inventory of what runs inside machines and clusters. Each agent sends a report at startup and every 6 hours.',
    add: 'Add agent',
    pendingTitle: (n: number) => `${n} ${n === 1 ? 'agent' : 'agents'} pending link`,
    pendingBody: 'No single machine was found for their report. Link them by hand or try again after syncing the account.',
    empty: 'No agents yet.',
    agent: 'Agent',
    resource: 'Resource',
    lastReport: 'Last report',
    versionCol: 'Version',
    machine: 'Machine',
    cluster: 'Cluster',
    mailboxTip: 'Leaves its reports in a bucket in its account, read on every sync',
    mailbox: 'Mailbox',
    privileged: 'Privileged',
    secretsTip: "Reads the pods' imagePullSecrets to scan, inside the cluster, the images the instance cannot reach",
    readsSecrets: 'Reads secrets',
    restrictedTip: 'Without CAP_DAC_READ_SEARCH: it cannot see apps in private paths or containers',
    restricted: 'Restricted',
    linkedManual: 'Linked by hand',
    linkedAuto: 'Linked automatically',
    unlinked: 'Not linked',
    rejected: (err: string) => `Last report rejected: ${err}`,
    link: 'Link',
    auto: 'Automatic',
    revoke: 'Revoke',
    revokeTitle: 'Revoke agent',
    revokeBefore: 'The token of',
    revokeAfter:
      ' stops working on its next send and the agent is unlinked: its inventory is no longer shown on the machine or cluster. This cannot be undone: to use it again you must create a new agent, which is linked again.',
    cancel: 'Cancel',
    revoked: (name: string) => `${name} revoked`,
    thresholdSaved: 'Threshold saved',
    staleAfter: 'Stale after',
    staleHint: "Hours without reporting after which an agent's data is marked as stale; it is still shown with its date",
    save: 'Save',
    name: 'Name',
    nameHint: 'To recognize it in the list; the machine is linked automatically by its instance id or its IP',
    client: 'Client',
    clientHint: "It is only linked to machines and clusters in this client's accounts. Without a client, to those of any client.",
    anyClient: 'Any',
    create: 'Create',
    copyToken: 'Copy the token now: it is not shown again.',
    copyTokenLabel: 'Copy token',
    hostCmd: 'On the machine, with Docker 25 or later:',
    clusterCmd: 'With kubectl and Helm pointing at the cluster:',
    copyCommand: 'Copy command',
    hostNoteBefore: 'Without',
    hostNoteMiddle: 'it runs in restricted mode. Do not use',
    clusterNoteBefore: 'Read-only and without access to secrets. On EKS, without',
    clusterNoteAfter: 'it is linked by the instances of its nodes.',
    done: 'Done',
    linked: (name: string) => `${name} linked`,
    unlinkedMsg: (name: string) => `${name} unlinked`,
    linkTitle: (name: string) => `Link ${name}`,
    searchPlaceholder: 'Name, instance id or IP',
    manualNote: 'A manual link is kept in later reports. «Automatic» hands the decision back to the agent.',
    unlink: 'Unlink',
  },
  {
    stateLabel: { never: 'Sin informes', active: 'Activo', stale: 'Obsoleto', revoked: 'Revocado' },
    endpoint: '<endpoint de agentes>',
    version: '<versión>',
    linkedTo: (name, res) => `${name} asociado a ${res}`,
    stillUnlinked: (name, note) => `${name} sigue sin asociar: ${note}`,
    noMatches: 'sin coincidencias',
    title: 'Agentes',
    intro: 'Inventario de lo que corre dentro de máquinas y clusters. Cada agente envía un informe al arrancar y cada 6 horas.',
    add: 'Añadir agente',
    pendingTitle: (n) => `${n} ${n === 1 ? 'agente pendiente' : 'agentes pendientes'} de asociar`,
    pendingBody: 'No se ha encontrado una única máquina para su informe. Asócialos a mano o vuelve a intentarlo tras sincronizar la cuenta.',
    empty: 'Todavía no hay agentes.',
    agent: 'Agente',
    resource: 'Recurso',
    lastReport: 'Último informe',
    versionCol: 'Versión',
    machine: 'Máquina',
    cluster: 'Cluster',
    mailboxTip: 'Deja sus informes en un bucket de su cuenta, que se lee en cada sync',
    mailbox: 'Buzón',
    privileged: 'Privilegiado',
    secretsTip: 'Lee los imagePullSecrets de los pods para escanear en el cluster las imágenes que la instancia no alcanza',
    readsSecrets: 'Lee secrets',
    restrictedTip: 'Sin CAP_DAC_READ_SEARCH: no ve las apps en rutas privadas ni los contenedores',
    restricted: 'Restringido',
    linkedManual: 'Asociado a mano',
    linkedAuto: 'Asociado automáticamente',
    unlinked: 'Sin asociar',
    rejected: (err) => `Último informe rechazado: ${err}`,
    link: 'Asociar',
    auto: 'Automático',
    revoke: 'Revocar',
    revokeTitle: 'Revocar agente',
    revokeBefore: 'El token de',
    revokeAfter:
      ' deja de funcionar en su siguiente envío y el agente se desasocia: su inventario deja de mostrarse en la máquina o el cluster. No se puede deshacer: para volver a usarlo hay que crear un agente nuevo, que se asocia de nuevo.',
    cancel: 'Cancelar',
    revoked: (name) => `${name} revocado`,
    thresholdSaved: 'Umbral guardado',
    staleAfter: 'Obsoleto tras',
    staleHint: 'Horas sin informar tras las que los datos de un agente se marcan como obsoletos; se siguen viendo con su fecha',
    save: 'Guardar',
    name: 'Nombre',
    nameHint: 'Para reconocerlo en la lista; la máquina se asocia sola por su id de instancia o su IP',
    client: 'Cliente',
    clientHint: 'Solo se asocia a máquinas y clusters de sus cuentas. Sin cliente, a los de cualquier cliente.',
    anyClient: 'Cualquiera',
    create: 'Crear',
    copyToken: 'Copia el token ahora: no se vuelve a mostrar.',
    copyTokenLabel: 'Copiar token',
    hostCmd: 'En la máquina, con Docker 25 o posterior:',
    clusterCmd: 'Con kubectl y Helm apuntando al cluster:',
    copyCommand: 'Copiar comando',
    hostNoteBefore: 'Sin',
    hostNoteMiddle: 'funciona en modo restringido. No uses',
    clusterNoteBefore: 'Solo lectura y sin acceso a secrets. En EKS, sin',
    clusterNoteAfter: 'se asocia por las instancias de sus nodos.',
    done: 'Hecho',
    linked: (name) => `${name} asociado`,
    unlinkedMsg: (name) => `${name} desasociado`,
    linkTitle: (name) => `Asociar ${name}`,
    searchPlaceholder: 'Nombre, id de instancia o IP',
    manualNote: 'La asociación manual se respeta en los siguientes informes. «Automático» devuelve la decisión al agente.',
    unlink: 'Desasociar',
  },
)
const stateColor: Record<AgentState, string> = { never: 'gray', active: 'teal', stale: 'yellow', revoked: 'red' }

// runCommand is the host agent's run command, or the cluster agent's Helm install.
function runCommand(kind: 'host' | 'cluster', token: string) {
  const t = L()
  if (kind === 'cluster') {
    return [
      `kubectl create namespace cloudminati`,
      `kubectl -n cloudminati create secret generic cloudminati-agent-token --from-literal=token='${token}'`,
      'helm install cloudminati-agent oci://ghcr.io/nachrivcost/charts/cloudminati-agent -n cloudminati \\',
      `  --set ingest.url=https://${t.endpoint} --set token.existingSecret=cloudminati-agent-token`,
    ].join('\n')
  }
  return [
    'sudo install -d -m 0755 /etc/cloudminati',
    `echo '${token}' | sudo install -m 0400 -o 65532 -g 65532 /dev/stdin /etc/cloudminati/agent-token`,
    'docker run -d --name cloudminati-agent --restart unless-stopped --uts host \\',
    '  --read-only --tmpfs /tmp --cap-drop ALL --cap-add DAC_READ_SEARCH \\',
    '  --security-opt no-new-privileges --security-opt label=disable \\',
    '  -v /:/host:ro -v /etc/cloudminati/agent-token:/run/token:ro \\',
    `  -e CLOUDMINATI_INGEST_URL=https://${t.endpoint} ghcr.io/nachrivcost/cloudminati-agent:${t.version}`,
  ].join('\n')
}

// AgentsPage manages the host and cluster agents and shows their state.
export function AgentsPage() {
  const qc = useQueryClient()
  const { data: agents = [] } = useQuery({ queryKey: ['agents'], queryFn: () => api.get<Agent[]>('/agents'), refetchInterval: 60_000 })
  const { data: settings } = useQuery({ queryKey: ['agent-settings'], queryFn: () => api.get<{ stale_hours: number }>('/agent-settings') })
  const [creating, create] = useDisclosure()
  const [linking, setLinking] = useState<Agent | null>(null)
  const [revoking, setRevoking] = useState<Agent | null>(null)
  const reload = () => qc.invalidateQueries({ queryKey: ['agents'] })
  const t = L()
  const pending = agents.filter((a) => !a.resource_id && a.state !== 'revoked' && a.last_report_at)
  const autoLink = async (a: Agent) => {
    try {
      const r = await api.post<Agent>(`/agents/${a.id}/auto-link`, {})
      if (r.resource_id) notifyOK(t.linkedTo(a.name, r.resource_name))
      else notifyOK(t.stillUnlinked(a.name, r.link_note ?? t.noMatches))
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack>
      <Group justify="space-between">
        <div>
          <Title order={2}>{t.title}</Title>
          <Text size="sm" c="dimmed">
            {t.intro}
          </Text>
        </div>
        <Button onClick={create.open}>{t.add}</Button>
      </Group>
      {pending.length > 0 && (
        <Alert color="yellow" variant="light" title={t.pendingTitle(pending.length)}>
          {t.pendingBody}
        </Alert>
      )}
      <Card withBorder p={0}>
        {agents.length === 0 ? (
          <Text size="sm" c="dimmed" p="md">{t.empty}</Text>
        ) : (
          <Table.ScrollContainer minWidth={760}>
            <Table verticalSpacing="sm">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>{t.agent}</Table.Th>
                  <Table.Th>{t.resource}</Table.Th>
                  <Table.Th>{t.lastReport}</Table.Th>
                  <Table.Th>{t.versionCol}</Table.Th>
                  <Table.Th />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {agents.map((a) => (
                  <Table.Tr key={a.id}>
                    <Table.Td>
                      <Text size="sm" fw={550}>{a.name}</Text>
                      <Group gap={4} mt={2}>
                        <Text size="xs" c="dimmed">{a.kind === 'host' ? t.machine : t.cluster}{a.client_name ? ` · ${a.client_name}` : ''}</Text>
                        {a.transport === 'bucket' && (
                          <Tooltip label={t.mailboxTip}>
                            <Badge size="xs" color="blue" variant="light">{t.mailbox}</Badge>
                          </Tooltip>
                        )}
                        {a.privileged && <Badge size="xs" color="red" variant="light">{t.privileged}</Badge>}
                        {a.pull_secrets && (
                          <Tooltip label={t.secretsTip}>
                            <Badge size="xs" color="orange" variant="light">{t.readsSecrets}</Badge>
                          </Tooltip>
                        )}
                        {a.restricted && (
                          <Tooltip label={t.restrictedTip}>
                            <Badge size="xs" color="gray" variant="light">{t.restricted}</Badge>
                          </Tooltip>
                        )}
                      </Group>
                    </Table.Td>
                    <Table.Td>
                      {a.resource_id ? (
                        <>
                          <Text size="sm" component={Link} to={`/resources/${a.resource_id}`} c="var(--cm-action)">{a.resource_name}</Text>
                          <Text size="xs" c="dimmed">{a.link_mode === 'manual' ? t.linkedManual : t.linkedAuto}</Text>
                        </>
                      ) : (
                        <>
                          <Text size="sm" c="dimmed">{t.unlinked}</Text>
                          {a.link_note && <Text size="xs" c="dimmed">{a.link_note}</Text>}
                        </>
                      )}
                    </Table.Td>
                    <Table.Td>
                      <Badge color={stateColor[a.state]} variant="light">{t.stateLabel[a.state]}</Badge>
                      {a.last_report_at && <Text size="xs" c="dimmed" mt={2}>{fmtDate(a.last_report_at)} · {ago(a.last_report_at)}</Text>}
                      {a.last_error && <Text size="xs" c="red" mt={2}>{t.rejected(a.last_error)}</Text>}
                    </Table.Td>
                    <Table.Td ff="monospace" fz="sm">{a.agent_version ?? '—'}</Table.Td>
                    <Table.Td>
                      {a.state !== 'revoked' && (
                        <Group gap={4} justify="flex-end" wrap="nowrap">
                          <Button size="compact-xs" variant="subtle" onClick={() => setLinking(a)}>{t.link}</Button>
                          <Button size="compact-xs" variant="subtle" onClick={() => autoLink(a)} disabled={!a.last_report_at}>{t.auto}</Button>
                          <Button size="compact-xs" variant="subtle" color="red" onClick={() => setRevoking(a)}>{t.revoke}</Button>
                        </Group>
                      )}
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        )}
      </Card>
      {settings && <StaleThreshold hours={settings.stale_hours} />}
      <CreateAgent opened={creating} onClose={() => { create.close(); reload() }} />
      {linking && <LinkAgent agent={linking} onClose={() => { setLinking(null); reload() }} />}
      <Modal opened={!!revoking} onClose={() => setRevoking(null)} title={t.revokeTitle}>
        <Stack>
          <Text size="sm">
            {t.revokeBefore} <b>{revoking?.name}</b>
            {t.revokeAfter}
          </Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setRevoking(null)}>{t.cancel}</Button>
            <Button
              color="red"
              onClick={async () => {
                try {
                  await api.post(`/agents/${revoking!.id}/revoke`, {})
                  notifyOK(t.revoked(revoking!.name))
                  setRevoking(null)
                  reload()
                } catch (e) {
                  notifyError(e)
                }
              }}
            >
              {t.revoke}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Stack>
  )
}

function StaleThreshold({ hours }: { hours: number }) {
  const qc = useQueryClient()
  const [value, setValue] = useState(hours)
  const t = L()
  const save = async () => {
    try {
      await api.put('/agent-settings', { stale_hours: value })
      notifyOK(t.thresholdSaved)
      qc.invalidateQueries({ queryKey: ['agent-settings'] })
      qc.invalidateQueries({ queryKey: ['agents'] })
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Card withBorder>
      <Group align="flex-end">
        <NumberInput
          label={t.staleAfter}
          description={t.staleHint}
          suffix=" h"
          min={1}
          max={720}
          allowDecimal={false}
          value={value}
          onChange={(v) => setValue(Number(v) || 1)}
          w={360}
        />
        <Button onClick={save} disabled={value === hours}>{t.save}</Button>
      </Group>
    </Card>
  )
}

function CreateAgent({ opened, onClose }: { opened: boolean; onClose: () => void }) {
  const [kind, setKind] = useState<'host' | 'cluster'>('host')
  const [name, setName] = useState('')
  const [client, setClient] = useState<string | null>(null)
  const [token, setToken] = useState<string | null>(null)
  const t = L()
  const { data: clients = [] } = useQuery({ queryKey: ['clients'], queryFn: () => api.get<Client[]>('/clients'), enabled: opened })
  const close = () => {
    setToken(null)
    setName('')
    setClient(null)
    onClose()
  }
  const submit = async () => {
    try {
      const a = await api.post<Agent & { token: string }>('/agents', { kind, name, client_id: client ? Number(client) : null })
      setToken(a.token)
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Modal opened={opened} onClose={close} title={t.add} size={token ? 'xl' : 'md'}>
      {!token ? (
        <Stack>
          <SegmentedControl value={kind} onChange={(v) => setKind(v as 'host' | 'cluster')} data={[{ value: 'host', label: t.machine }, { value: 'cluster', label: t.cluster }]} />
          <TextInput label={t.name} description={t.nameHint} value={name} onChange={(e) => setName(e.currentTarget.value)} />
          <Select
            label={t.client}
            description={t.clientHint}
            placeholder={t.anyClient}
            clearable
            searchable
            data={clients.map((c) => ({ value: String(c.id), label: c.name }))}
            value={client}
            onChange={setClient}
          />
          <Button onClick={submit} disabled={!name.trim()}>{t.create}</Button>
        </Stack>
      ) : (
        <Stack>
          <Alert color="yellow" variant="light">{t.copyToken}</Alert>
          <Group gap="xs" wrap="nowrap">
            <Code style={{ flex: 1, wordBreak: 'break-all' }}>{token}</Code>
            <CopyButton value={token}>
              {({ copied, copy }) => (
                <ActionIcon variant="subtle" onClick={copy} aria-label={t.copyTokenLabel}>{copied ? <IconCheck size={16} /> : <IconCopy size={16} />}</ActionIcon>
              )}
            </CopyButton>
          </Group>
          <Text size="sm">{kind === 'host' ? t.hostCmd : t.clusterCmd}</Text>
          <div style={{ position: 'relative' }}>
            <Code block>{runCommand(kind, token)}</Code>
            <CopyButton value={runCommand(kind, token)}>
              {({ copied, copy }) => (
                <ActionIcon variant="subtle" onClick={copy} aria-label={t.copyCommand} style={{ position: 'absolute', top: 6, right: 6 }}>
                  {copied ? <IconCheck size={16} /> : <IconCopy size={16} />}
                </ActionIcon>
              )}
            </CopyButton>
          </div>
          {kind === 'host' ? (
            <Text size="xs" c="dimmed">{t.hostNoteBefore} <code>--cap-add DAC_READ_SEARCH</code> {t.hostNoteMiddle} <code>--init</code>.</Text>
          ) : (
            <Text size="xs" c="dimmed">{t.clusterNoteBefore} <code>cluster.id</code> {t.clusterNoteAfter}</Text>
          )}
          <Group justify="flex-end">
            <Button onClick={close}>{t.done}</Button>
          </Group>
        </Stack>
      )}
    </Modal>
  )
}

function LinkAgent({ agent, onClose }: { agent: Agent; onClose: () => void }) {
  const [query, setQuery] = useState('')
  const type = agent.kind === 'host' ? 'vm' : 'k8s_cluster'
  const t = L()
  const { data } = useQuery({
    queryKey: ['agent-link-search', type, query],
    queryFn: () => api.get<SearchPage>(`/search?q=${encodeURIComponent(`type:${type} ${query}`)}`),
    enabled: query.trim().length >= 2,
  })
  const options = (data?.results ?? []).filter((r) => !r.deleted_at).slice(0, 20)
  const label = (r: (typeof options)[number]) => `${r.name || r.native_id} · ${r.native_id} · ${r.client.name} / ${r.account.name}`
  const link = async (resourceID: number | null) => {
    try {
      await api.put(`/agents/${agent.id}/resource`, { resource_id: resourceID })
      notifyOK(resourceID ? t.linked(agent.name) : t.unlinkedMsg(agent.name))
      onClose()
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Modal opened onClose={onClose} title={t.linkTitle(agent.name)}>
      <Stack>
        <Autocomplete
          label={agent.kind === 'host' ? t.machine : t.cluster}
          placeholder={t.searchPlaceholder}
          value={query}
          onChange={setQuery}
          data={options.map((r) => ({ value: String(r.resource_id), label: label(r) }))}
          onOptionSubmit={(v) => link(Number(v))}
          filter={({ options }) => options}
        />
        <Text size="xs" c="dimmed">{t.manualNote}</Text>
        {agent.resource_id && (
          <Group justify="flex-end">
            <Button variant="subtle" color="red" onClick={() => link(null)}>{t.unlink}</Button>
          </Group>
        )}
      </Stack>
    </Modal>
  )
}
