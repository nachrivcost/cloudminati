import type { InventoryStatus, ResourceInventory, SoftwareMatch } from './api'
import { messages } from './i18n'

type ScanStatus = ResourceInventory['images'][number]['scan_status']

const L = messages(
  {
    status: {
      ok: 'Inventoried',
      no_agent: 'No agent',
      agent_stale: 'Agent not reporting',
      registry_inaccessible: 'Registry inaccessible',
      runtime_only: 'Runtime only',
      not_supported: 'Type not supported',
      pending_scan: 'Pending scan',
      scan_failed: 'Scan failed',
    } as Record<InventoryStatus, string>,
    scan: {
      pending: 'pending',
      scanning: 'scanning',
      scanned: 'scanned',
      scan_failed: 'failed',
      inaccessible: 'inaccessible',
    } as Record<ScanStatus, string>,
    kind: {
      runtime: 'Runtime',
      os_package: 'OS package',
      library: 'Library',
    } as Record<SoftwareMatch['kind'], string>,
    workload: (d: string | undefined, cluster: boolean) => `workload image ${d}${cluster ? ' (scanned in the cluster)' : ''}`,
    container: (d: string | undefined) => `container image ${d}`,
    agent: 'on the machine (agent)',
    runtime: 'function runtime',
    resource: 'resource image',
  },
  {
    status: {
      ok: 'Inventariado',
      no_agent: 'Sin agente',
      agent_stale: 'Agente sin reportar',
      registry_inaccessible: 'Registry inaccesible',
      runtime_only: 'Solo runtime',
      not_supported: 'Tipo no soportado',
      pending_scan: 'Pendiente de escaneo',
      scan_failed: 'Escaneo fallido',
    },
    scan: {
      pending: 'pendiente',
      scanning: 'escaneando',
      scanned: 'escaneada',
      scan_failed: 'fallida',
      inaccessible: 'inaccesible',
    },
    kind: {
      runtime: 'Runtime',
      os_package: 'Paquete del SO',
      library: 'Librería',
    },
    workload: (d, cluster) => `imagen del workload ${d}${cluster ? ' (escaneada en el cluster)' : ''}`,
    container: (d) => `imagen del contenedor ${d}`,
    agent: 'en la máquina (agente)',
    runtime: 'runtime de la función',
    resource: 'imagen del recurso',
  },
)

function live<K extends string>(get: () => Record<K, string>): Record<K, string> {
  const o = {} as Record<K, string>
  for (const k of Object.keys(get()) as K[]) Object.defineProperty(o, k, { get: () => get()[k], enumerable: true })
  return o
}

export const inventoryStatusLabel = live(() => L().status)

export const inventoryStatusColor: Record<InventoryStatus, string> = {
  ok: 'green',
  no_agent: 'gray',
  agent_stale: 'yellow',
  registry_inaccessible: 'red',
  runtime_only: 'blue',
  not_supported: 'gray',
  pending_scan: 'yellow',
  scan_failed: 'red',
}

export const scanStatusLabel = live(() => L().scan)

export const kindLabel = live(() => L().kind)

// shortImage keeps the repository and the first characters of the digest.
export function shortImage(ref: string): string {
  const [repo, digest = ''] = ref.split('@')
  return `${repo}@${digest.slice(0, 19)}…`
}

// origin says in words where a match comes from.
export function origin(m: SoftwareMatch): string {
  const t = L()
  if (m.via === 'workload') return t.workload(m.detail, m.source === 'cluster_agent')
  if (m.via === 'container') return t.container(m.detail)
  if (m.source === 'agent') return t.agent
  if (m.source === 'runtime') return t.runtime
  return t.resource
}
