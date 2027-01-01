// Display helpers shared by the pages.
import { locale, messages } from './i18n'

const L = messages(
  {
    never: 'never',
    secondsAgo: 'a few seconds ago',
    minAgo: (n: number) => `${n} min ago`,
    hoursAgo: (n: number) => `${n} h ago`,
    daysAgo: (n: number) => (n === 1 ? '1 day ago' : `${n} days ago`),
    status: {
      active: 'active',
      pending: 'pending',
      no_access: 'no access',
      removed_from_org: 'left the organization',
      disabled: 'disabled',
      queued: 'queued',
      running: 'running',
      completed: 'completed',
      partial: 'partial',
      error: 'error',
    } as Record<string, string>,
    provider: { aws: 'AWS', gcp: 'GCP', synthetic: 'Synthetic' } as Record<string, string>,
    providerAccounts: { aws: 'AWS accounts', gcp: 'GCP projects', synthetic: 'Synthetic' } as Record<string, string>,
    typePlural: {
      vm: 'Virtual machines',
      k8s_cluster: 'Kubernetes clusters',
      managed_db: 'Databases',
      load_balancer: 'Load balancers',
      cdn: 'CDN',
      vpc: 'Virtual networks',
      subnet: 'Subnets',
      routes: 'Route tables',
      object_storage: 'Buckets',
      serverless_function: 'Functions',
      serverless_container: 'Serverless containers',
      crypto_key: 'Cryptographic keys',
    } as Record<string, string>,
    typeSingular: {
      vm: 'Virtual machine',
      k8s_cluster: 'Kubernetes cluster',
      managed_db: 'Managed database',
      load_balancer: 'Load balancer',
      cdn: 'CDN',
      vpc: 'Virtual network',
      subnet: 'Subnet',
      routes: 'Routes',
      object_storage: 'Object storage',
      serverless_function: 'Serverless function',
      certificate: 'Certificate',
      serverless_container: 'Serverless container',
      crypto_key: 'Cryptographic key',
    } as Record<string, string>,
    change: {
      delete: 'deleted',
      rename: 'renamed',
      tags: 'tags changed',
      state: 'state change',
      size: 'size change',
      version: 'version change',
      network: 'network change',
      other: 'modified',
    } as Record<string, string>,
  },
  {
    never: 'nunca',
    secondsAgo: 'hace unos segundos',
    minAgo: (n) => `hace ${n} min`,
    hoursAgo: (n) => `hace ${n} h`,
    daysAgo: (n) => (n === 1 ? 'hace 1 día' : `hace ${n} días`),
    status: {
      active: 'activa',
      pending: 'pendiente',
      no_access: 'sin acceso',
      removed_from_org: 'fuera de la organización',
      disabled: 'desactivada',
      queued: 'en cola',
      running: 'en curso',
      completed: 'completada',
      partial: 'parcial',
      error: 'error',
    },
    provider: { aws: 'AWS', gcp: 'GCP', synthetic: 'Sintético' },
    providerAccounts: { aws: 'Cuentas AWS', gcp: 'Proyectos GCP', synthetic: 'Sintéticas' },
    typePlural: {
      vm: 'Máquinas virtuales',
      k8s_cluster: 'Clusters Kubernetes',
      managed_db: 'Bases de datos',
      load_balancer: 'Balanceadores',
      cdn: 'CDN',
      vpc: 'Redes virtuales',
      subnet: 'Subredes',
      routes: 'Tablas de rutas',
      object_storage: 'Buckets',
      serverless_function: 'Funciones',
      serverless_container: 'Contenedores serverless',
      crypto_key: 'Claves criptográficas',
    },
    typeSingular: {
      vm: 'Máquina virtual',
      k8s_cluster: 'Cluster de Kubernetes',
      managed_db: 'Base de datos gestionada',
      load_balancer: 'Balanceador de carga',
      cdn: 'CDN',
      vpc: 'Red virtual',
      subnet: 'Subred',
      routes: 'Rutas',
      object_storage: 'Almacenamiento de objetos',
      serverless_function: 'Función serverless',
      certificate: 'Certificado',
      serverless_container: 'Contenedor serverless',
      crypto_key: 'Clave criptográfica',
    },
    change: {
      delete: 'eliminado',
      rename: 'renombrado',
      tags: 'tags modificados',
      state: 'cambio de estado',
      size: 'cambio de tamaño',
      version: 'cambio de versión',
      network: 'cambio de red',
      other: 'modificado',
    },
  },
)

export function fmtDate(s: string | null | undefined): string {
  if (!s) return '—'
  return new Date(s).toLocaleString(locale(), { dateStyle: 'short', timeStyle: 'short' })
}

export function ago(s: string | null | undefined): string {
  const t = L()
  if (!s) return t.never
  const secs = Math.round((Date.now() - new Date(s).getTime()) / 1000)
  if (secs < 60) return t.secondsAgo
  if (secs < 3600) return t.minAgo(Math.round(secs / 60))
  if (secs < 86400) return t.hoursAgo(Math.round(secs / 3600))
  return t.daysAgo(Math.round(secs / 86400))
}

export const statusColor: Record<string, string> = {
  active: 'green',
  pending: 'yellow',
  no_access: 'red',
  removed_from_org: 'gray',
  disabled: 'gray',
  queued: 'blue',
  running: 'blue',
  completed: 'green',
  partial: 'orange',
  error: 'red',
}

// Each label falls back to the key it was given.
export const statusLabel = (k: string) => L().status[k] ?? k
export const providerLabel = (k: string) => L().provider[k] ?? k
export const providerAccounts = (k: string) => L().providerAccounts[k] ?? k
export const typePlural = (k: string) => L().typePlural[k] ?? k
export const typeSingular = (k: string) => L().typeSingular[k] ?? k
export const changeLabel = (k: string) => L().change[k] ?? k

const productNames: Record<string, string> = {
  mysql: 'MySQL',
  postgresql: 'PostgreSQL',
  kubernetes: 'Kubernetes',
  oracle: 'Oracle',
  sqlserver: 'SQL Server',
  mariadb: 'MariaDB',
}

export const productLabel = (p: string) => productNames[p] ?? p
