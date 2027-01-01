import type { CertEntry, CertMatch, CertSource, CertStatus } from './api'
import { messages } from './i18n'

const L = messages(
  {
    status: { valid: 'valid', expiring: 'expiring', expired: 'expired' },
    weak: { short_rsa_key: 'short RSA key', weak_signature: 'weak signature' },
    source: { provider: 'provider', host_file: 'file on host', k8s_secret: 'TLS secret', cert_manager: 'cert-manager' },
    noDate: 'no date',
    expiredAgo: (d: number) => (d === 1 ? 'expired 1 day ago' : `expired ${d} days ago`),
    today: 'expires today',
    inDays: (d: number) => (d === 1 ? 'in 1 day' : `in ${d} days`),
  },
  {
    status: { valid: 'vigente', expiring: 'caduca pronto', expired: 'caducado' },
    weak: { short_rsa_key: 'clave RSA corta', weak_signature: 'firma débil' },
    source: { provider: 'proveedor', host_file: 'fichero en máquina', k8s_secret: 'secreto TLS', cert_manager: 'cert-manager' },
    noDate: 'sin fecha',
    expiredAgo: (d) => `caducó hace ${d} ${d === 1 ? 'día' : 'días'}`,
    today: 'caduca hoy',
    inDays: (d) => `en ${d} ${d === 1 ? 'día' : 'días'}`,
  },
)

export const certStatusLabel: Record<CertStatus, string> = {
  get valid() { return L().status.valid },
  get expiring() { return L().status.expiring },
  get expired() { return L().status.expired },
}
export const certStatusColor: Record<CertStatus, string> = { valid: 'green', expiring: 'orange', expired: 'red' }

export const weakLabel: Record<string, string> = {
  get short_rsa_key() { return L().weak.short_rsa_key },
  get weak_signature() { return L().weak.weak_signature },
}

export const certSourceLabel: Record<CertSource, string> = {
  get provider() { return L().source.provider },
  get host_file() { return L().source.host_file },
  get k8s_secret() { return L().source.k8s_secret },
  get cert_manager() { return L().source.cert_manager },
}

// keyLabel reads "RSA 2048", "ECDSA P-256" or "Ed25519".
export function keyLabel(c: Pick<CertEntry, 'key_algorithm' | 'key_bits' | 'key_curve'>): string {
  switch (c.key_algorithm) {
    case 'rsa':
      return `RSA ${c.key_bits ?? ''}`.trim()
    case 'ecdsa':
      return c.key_curve ? `ECDSA ${c.key_curve}` : `ECDSA ${c.key_bits ?? ''}`.trim()
    case 'ed25519':
      return 'Ed25519'
    case undefined:
    case '':
      return '—'
  }
  return c.key_algorithm ?? '—'
}

// certName is what identifies a certificate to a person: its first name, or its subject.
export function certName(c: Pick<CertMatch, 'sans' | 'subject'>): string {
  return c.sans[0] ?? c.subject?.replace(/^CN=/, '') ?? '—'
}

// daysLeft is the whole days until notAfter, negative once it has passed.
export function daysLeft(notAfter: string | null): number | null {
  if (!notAfter) return null
  return Math.floor((new Date(notAfter).getTime() - Date.now()) / 86_400_000)
}

export function expiryText(notAfter: string | null): string {
  const t = L()
  const d = daysLeft(notAfter)
  if (d === null) return t.noDate
  if (d < 0) return t.expiredAgo(-d)
  if (d === 0) return t.today
  return t.inDays(d)
}
