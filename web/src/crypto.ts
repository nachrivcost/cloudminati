import type { CryptoMatch } from './api'
import { messages } from './i18n'

const L = messages(
  {
    quantumVulnerable: 'Quantum-vulnerable',
    quantumSafe: 'Quantum-safe',
    pq: 'Post-quantum key exchange',
    noPQ: 'No post-quantum key exchange',
    weak: 'Weak',
    oldProtocol: 'old protocol',
    weakCipher: 'weak ciphers',
    managed: { provider: 'managed by the provider', customer: 'customer managed' } as Record<string, string>,
    usage: { encrypt: 'encryption', sign: 'signing', mac: 'MAC', key_agreement: 'key agreement', kem: 'key encapsulation', wrap: 'key wrapping' } as Record<string, string>,
  },
  {
    quantumVulnerable: 'Vulnerable a la computación cuántica',
    quantumSafe: 'Resistente a la computación cuántica',
    pq: 'Intercambio de claves poscuántico',
    noPQ: 'Sin intercambio de claves poscuántico',
    weak: 'Débil',
    oldProtocol: 'protocolo antiguo',
    weakCipher: 'cifrados débiles',
    managed: { provider: 'gestionada por el proveedor', customer: 'gestionada por el cliente' },
    usage: { encrypt: 'cifrado', sign: 'firma', mac: 'MAC', key_agreement: 'acuerdo de claves', kem: 'encapsulado de claves', wrap: 'envoltura de claves' },
  },
)

export const cryptoText = L

const family: Record<string, string> = {
  rsa: 'RSA', ec: 'EC', ed25519: 'Ed25519', sm2: 'SM2', aes: 'AES', hmac: 'HMAC',
  'ml-dsa': 'ML-DSA', 'ml-kem': 'ML-KEM', 'slh-dsa': 'SLH-DSA', 'x-wing': 'X-Wing', other: '?',
}

// algorithmLabel words a key's algorithm: "RSA 2048", "EC P-256", "ML-DSA-65", "AES 256 GCM".
export function algorithmLabel(m: CryptoMatch): string {
  const f = family[m.algorithm ?? ''] ?? m.algorithm ?? ''
  if (m.algorithm === 'ml-dsa' || m.algorithm === 'ml-kem' || m.algorithm === 'slh-dsa') return [f, m.parameter].filter(Boolean).join('-')
  return [f, m.curve || (m.key_bits ? String(m.key_bits) : ''), m.algorithm === 'ec' ? '' : m.parameter].filter(Boolean).join(' ')
}

export const protocolLabel = (v: string) => (v === 'ssl3' ? 'SSL 3.0' : `TLS ${v}`)

// protocolsLabel words the versions a listener accepts: "TLS 1.2, TLS 1.3".
export const protocolsLabel = (vs?: string[]) => (vs ?? []).map(protocolLabel).join(', ')

export function weakLabel(m: CryptoMatch): string {
  const t = L()
  return (m.weak ?? []).map((w) => (w === 'old_protocol' ? t.oldProtocol : t.weakCipher)).join(', ')
}
