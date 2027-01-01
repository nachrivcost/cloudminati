// Client for the /api of the Go server: JSON, session cookie and the X-CSRF-Token header.

let csrfToken = ''

export function setCSRF(token: string) {
  csrfToken = token
}

export class APIError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && csrfToken) headers['X-CSRF-Token'] = csrfToken
  // The browser resolves '..' in a path, which would send the request to another endpoint.
  if (new URL('/api' + path, window.location.origin).pathname !== '/api' + path.split(/[?#]/)[0]) throw new APIError(400, 'invalid path')
  const resp = await fetch('/api' + path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
  })
  if (resp.status === 204) return undefined as T
  const text = await resp.text()
  const data = text ? JSON.parse(text) : undefined
  if (!resp.ok) {
    if (resp.status === 401 && path !== '/auth/login' && path !== '/auth/status') {
      window.dispatchEvent(new Event('cloudminati:unauthorized'))
    }
    throw new APIError(resp.status, data?.error ?? resp.statusText)
  }
  return data as T
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body: unknown = {}) => request<T>('POST', path, body),
  patch: <T>(path: string, body: unknown) => request<T>('PATCH', path, body),
  put: <T>(path: string, body: unknown) => request<T>('PUT', path, body),
  del: (path: string) => request<void>('DELETE', path),
}

export type User = {
  id: number
  email: string
  display_name: string
  role: 'admin' | 'user'
  auth_source: 'local' | 'oidc'
  disabled: boolean
  last_login_at: string | null
  created_at: string
}

export type OIDCSettings = {
  enabled: boolean
  issuer: string
  client_id: string
  has_secret: boolean
  scopes: string[]
  groups_claim: string
  admin_groups: string[]
  user_groups: string[]
  default_role: '' | 'user'
  public_url: string
  button_label: string
  callback_url: string
}

export type Client = { id: number; name: string; created_at: string }
export type Project = { id: number; client_id: number; name: string; created_at: string }

export type Account = {
  id: number
  provider: string
  external_id: string
  name: string
  project_id: number | null
  role_arn: string | null
  connection_id: number | null
  status: string
  last_sync_at: string | null
  last_sync_status: string | null
  next_sync_at: string | null
  enabled_regions: string[]
  created_at: string
}

export type Connection = {
  id: number
  provider: string
  name: string
  credential_mode: string
  has_credential: boolean
  default_role_name: string | null
  created_at: string
}

export type DiscoverySource = {
  id: number
  provider: string
  kind: string
  external_id: string
  name: string
  connection_id: number
  role_arn: string | null
  interval_seconds: number
  next_run_at: string | null
  last_run_at: string | null
  last_status: 'ok' | 'failed' | null
  last_error: string | null
  last_found: number | null
  trail_uri: string | null
  trail_account_id: string | null
  created_at: string
}

export type AccountMove = {
  from_project_id: number | null
  from_project: string | null
  to_project_id: number | null
  to_project: string | null
  moved_at: string
  moved_by: string | null
}

export type Onboarding = {
  external_id: string
  trusted_principal_arn: string
  role_name: string
  template_url: string
  quick_create_url?: string
  stackset_quick_create_url?: string
  problems: string[]
}

export type Validation = {
  ok: boolean
  identity?: string
  services: { service: string; ok: boolean; error?: string }[]
  error?: string
  onboarding?: Onboarding
}

export type ScopeResult = {
  region: string
  collector: string
  ok: boolean
  error?: string
  seen: number
  created: number
  updated: number
  deleted: number
}

export type SyncRun = {
  id: number
  account_id: number
  trigger: string
  status: string
  queued_at: string
  started_at: string | null
  finished_at: string | null
  scopes: ScopeResult[]
  stats: { scopes?: number; failed?: number; seen?: number; created?: number; updated?: number; deleted?: number; missing_permission?: string[] }
  error_summary: string | null
}

export type NormalizedType = {
  id: string
  label_es: string
  native_types: { provider: string; provider_type: string }[]
}

export type SearchResult = {
  resource_id: number
  name: string
  native_id: string
  provider: string
  provider_type: string
  normalized_type: string
  region: string
  state: string
  deleted_at: string | null
  version?: string | null
  match?: { value: string; ip_kind?: string; valid_from: string; valid_to: string | null }
  software?: SoftwareMatch[]
  certificates?: CertMatch[]
  crypto?: CryptoMatch[]
  client: { id: number; name: string }
  project: { id: number; name: string }
  account: { id: number; external_id: string; name: string }
}

export type SearchGroup = { id: number; name: string; client?: string; project?: string; count: number }

export type SearchExplain = { key: string; args?: string[] }

export type SearchPage = {
  query: { kind: string; term?: string; deleted: boolean; explain: SearchExplain[] }
  results: SearchResult[]
  total: number
  total_capped: boolean
  next_cursor?: string
  groups?: SearchGroup[]
  indeterminate?: SearchResult[]
  indeterminate_total?: number
  not_inventoried?: { status: InventoryStatus; count: number }[]
  software?: { package: string; resources: number }
  elements?: SearchElement[]
  elements_capped?: boolean
  certificates?: { count: number; query: string }
  certificates_unlinked?: number
}

export type SearchElement = { level: 'client' | 'project' | 'account'; id: number; name: string; client?: string; project?: string; value: string }

export type SoftwareMatch = {
  package: string
  ecosystem: string
  version: string
  kind: 'os_package' | 'runtime' | 'library'
  source: 'agent' | 'registry' | 'runtime' | 'cluster_agent'
  location?: string
  via?: 'container' | 'workload' | 'serverless'
  detail?: string
  image?: string
}

export type InventoryStatus =
  | 'ok' | 'no_agent' | 'agent_stale' | 'registry_inaccessible' | 'runtime_only' | 'not_supported' | 'pending_scan' | 'scan_failed'

export type ResourceInventory = {
  status: { status: InventoryStatus; reason: string | null; updated_at: string } | null
  own: { source: SoftwareMatch['source']; collected_at: string; agent_id: number | null; agent_name: string | null } | null
  images: {
    id: number
    reference: string
    via: string
    detail: string
    scan_status: 'pending' | 'scanning' | 'scanned' | 'scan_failed' | 'inaccessible'
    scan_reason: string | null
    os_name: string | null
    os_version: string | null
    scanned_at: string | null
    scan_source: SoftwareMatch['source'] | null
  }[]
  items: {
    package: string
    ecosystem: string
    kind: SoftwareMatch['kind']
    version: string
    location: string | null
    source: SoftwareMatch['source']
    image_id: number | null
  }[]
  truncated: boolean
}

export type Period = { value: string; kind?: string; valid_from: string; valid_to: string | null }

export type Resource = {
  id: number
  provider: string
  provider_type: string
  normalized_type: string
  native_id: string
  arn_or_self_link: string
  name: string
  region: string
  state: string
  version: { product: string | null; raw: string | null; ecosystem: string | null } | null
  tags: Record<string, string>
  attributes: Record<string, unknown>
  ips: Period[]
  fqdns: Period[]
  first_seen_at: string
  created_at_provider: string | null
  reconstructed: boolean
  tracking_since: string
  last_changed_at: string
  deleted_at: string | null
  last_sync_at: string | null
  client: { id: number; name: string } | null
  project: { id: number; name: string } | null
  account: { id: number; name: string; external_id: string }
}

export type Attribution = {
  attribution: 'pending' | 'done' | 'none' | 'before_audit'
  author_type: 'person' | 'machine' | 'provider_service' | 'unknown' | null
  author_id: string | null
  author_role: string | null
  author_session: string | null
  unknown_reason: string | null
}

export type ChangeEvent = Attribution & {
  id: number
  occurred_at: string
  change_kind: string
  field: string | null
  old_value: unknown
  new_value: unknown
  source: string
}

export type EventPage = { events: ChangeEvent[]; total: number }

export type Summary = {
  client: Client
  type_counts: Record<string, number>
  projects: (Project & {
    type_counts: Record<string, number>
    accounts: (Account & { type_counts: Record<string, number> })[]
  })[]
}

export type ScopeRef = { scope: 'global' | 'client' | 'project' | 'account'; id: number; name: string }

export type OverviewChild = {
  id: number
  name: string
  provider?: string
  external_id?: string
  status?: string
  accounts: number
  problems: number
  resources: number
  oldest_sync_at: string | null
  types: Record<string, number>
}

export type AccountHealth = { account: ScopeRef; client: string; project: string; status: string; last_sync_status: string | null; last_sync_at: string | null }

export type Overview = {
  certificates?: CertCounts
  crypto?: CryptoCounts
  scope: ScopeRef['scope']
  path: ScopeRef[]
  account?: Account
  clients: number
  projects: number
  accounts: number
  pending_accounts: number
  resources: number
  providers: { provider: string; accounts: number; resources: number }[]
  health: {
    ok: number
    problems: number
    disabled: number
    never_synced: number
    oldest_sync_at: string | null
    problem_accounts: AccountHealth[]
    oldest_accounts: AccountHealth[]
  }
  types: { type: string; count: number }[]
  versions: { type: string; product: string; ecosystem: string; version: string; count: number }[]
  child_kind?: 'client' | 'project' | 'account'
  children: OverviewChild[]
  changes: (Attribution & {
    id: number
    occurred_at: string
    change_kind: string
    field: string | null
    resource_id: number
    resource_name: string
    normalized_type: string
    account: ScopeRef
    source: string
  })[]
  tracking_since?: string
}

export type AccountRow = {
  id: number
  name: string
  external_id: string
  provider: string
  status: string
  last_sync_at: string | null
  last_sync_status: string | null
  problem: boolean
  resources: number
  client: { id: number; name: string }
  project: { id: number; name: string }
}

export type RetentionPolicy = { deleted_resource_days: number; change_event_days: number }

export type RetentionRun = {
  at: string
  manual: boolean
  policy: RetentionPolicy
  deleted_resources: number
  change_events: number
  dropped_partitions: string[]
  busy_partitions: string[]
  skipped?: boolean
}

export type Retention = { policy: RetentionPolicy; default: RetentionPolicy; max_days: number; last_run: RetentionRun | null; running: boolean }

export type RegistryCredential = { id: number; host: string; username: string; created_at: string }

export type AgentState = 'never' | 'active' | 'stale' | 'revoked'

export type Agent = {
  id: number
  kind: 'host' | 'cluster'
  name: string
  transport: 'https' | 'bucket'
  token_prefix: string | null
  privileged: boolean
  restricted: boolean
  pull_secrets: boolean
  client_id: number | null
  client_name: string | null
  resource_id: number | null
  resource_name: string | null
  agent_version: string | null
  last_report_at: string | null
  link_mode: 'auto' | 'manual' | null
  link_note: string | null
  last_error: string | null
  revoked_at: string | null
  created_at: string
  state: AgentState
}

export type AttributeType = 'bool' | 'text' | 'number' | 'date' | 'enum' | 'multi_enum'
export type Level = 'client' | 'project' | 'account' | 'resource'

export type AttributeDefinition = {
  id: number
  name: string
  type: AttributeType
  levels: Level[]
  options: string[]
  created_at: string
  value_count: number
}

export type AttributeValue = {
  definition: AttributeDefinition
  value: boolean | string | number | string[] | null
  updated_at: string | null
  updated_by: string | null
}

export type Note = { id: number; body: string; author_id: number | null; author: string | null; created_at: string; updated_at: string }
export type DocLink = { id: number; title: string; url: string; created_by_id: number | null; created_by: string | null; created_at: string }

// Certificates.
export type CertStatus = 'valid' | 'expiring' | 'expired'
export type CertSource = 'provider' | 'host_file' | 'k8s_secret' | 'cert_manager'

export type CertMatch = {
  key?: string
  sha256?: string
  subject?: string
  issuer?: string
  sans: string[]
  not_after: string | null
  key_algorithm?: string
  key_bits?: number
  signature_algorithm?: string
  source: CertSource
  location?: string
  status: CertStatus | ''
  weak?: string[]
}

export type CertCounts = { total: number; expired: number; expiring: number; weak: number }

export type CertEntry = {
  key: string
  sha256?: string
  subject?: string
  issuer?: string
  serial?: string
  sans: string[]
  not_before?: string | null
  not_after: string | null
  key_algorithm?: string
  key_bits?: number
  key_curve?: string
  signature_algorithm?: string
  self_signed: boolean
  status: CertStatus | ''
  weak: string[]
  locations: number
  sources: CertSource[]
  clients: string[]
}

export type CertList = { entries: CertEntry[]; total: number; counts: CertCounts }

export type CertResource = { id: number; name: string; normalized_type: string; provider_type: string; provider: string }

export type CertPlace = {
  source: CertSource
  where?: string
  resource?: CertResource
  agent?: { id: number; name: string }
  client?: { id: number; name: string }
  project?: { id: number; name: string }
  account?: { id: number; name: string }
  last_seen_at: string
}

export type CertDetail = CertEntry & { first_seen_at?: string; places: CertPlace[]; used_by: CertResource[] }

export type ResourceCertificates = { own: CertEntry[]; agent: CertEntry[]; uses: CertEntry[] }

export type CertPolicy = { min_rsa_bits: number; weak_hashes: string[]; expiring_days: number }
export type CertPolicyResponse = { policy: CertPolicy; default: CertPolicy; known_hashes: string[] }

// Cryptographic inventory.
export type CryptoMatch = {
  kind: 'key' | 'tls'
  name: string
  algorithm?: string
  key_bits?: number
  curve?: string
  parameter?: string
  usage?: string
  managed_by?: 'provider' | 'customer'
  quantum_vulnerable?: boolean
  policy?: string
  protocols?: string[]
  ciphers?: string[]
  pq_key_exchange?: boolean
  weak?: string[]
  weak_ciphers?: string[]
}

export type CryptoCounts = { keys: number; quantum_vulnerable: number; tls_resources: number; weak: number; no_pq: number }

export type CryptoPolicy = { min_tls: string; weak_ciphers: string[] }
export type CryptoPolicyResponse = { policy: CryptoPolicy; default: CryptoPolicy; protocols: string[] }
