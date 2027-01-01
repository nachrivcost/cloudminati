import type { Attribution } from './api'
import { messages } from './i18n'

const L = messages(
  {
    typeLabel: {
      person: 'Person',
      machine: 'Role or machine identity',
      provider_service: 'Provider service',
    } as Record<string, string>,
    reasonLabel: {
      provider_unknown: 'the provider does not identify the author',
      audit_unavailable: "no access to the account's audit log",
      audit_out_of_window: 'outside the audit window',
      no_matching_event: 'no audit event explains it',
    } as Record<string, string>,
    unknown: 'Unknown',
    role: (r: string) => `role ${r}`,
    session: (s: string) => `session ${s}`,
    pending: 'Pending attribution',
    noAuthor: 'No author',
    beforeAudit: 'before the audit log was read',
    baseline: 'Present in the first sync',
  },
  {
    typeLabel: {
      person: 'Persona',
      machine: 'Rol o identidad de máquina',
      provider_service: 'Servicio del proveedor',
    },
    reasonLabel: {
      provider_unknown: 'el proveedor no identifica al autor',
      audit_unavailable: 'sin acceso a la auditoría de la cuenta',
      audit_out_of_window: 'fuera de la ventana de auditoría',
      no_matching_event: 'sin evento de auditoría que lo explique',
    },
    unknown: 'Desconocido',
    role: (r) => `rol ${r}`,
    session: (s) => `sesión ${s}`,
    pending: 'Pendiente de atribución',
    noAuthor: 'Sin autor',
    beforeAudit: 'anterior a la lectura de la auditoría',
    baseline: 'Presente en la primera sincronización',
  },
)

// authorText is the entity name first and the type with role or session as secondary data.
export function authorText(a: Attribution, kind?: string): { name: string; detail?: string } {
  const t = L()
  if (a.author_type === 'unknown') return { name: t.unknown, detail: a.unknown_reason ? t.reasonLabel[a.unknown_reason] ?? a.unknown_reason : undefined }
  if (a.author_type) {
    const extra = [a.author_role && a.author_role !== a.author_id ? t.role(a.author_role) : '', a.author_session && a.author_session !== a.author_id ? t.session(a.author_session) : '']
      .filter(Boolean)
      .join(' · ')
    return { name: a.author_id ?? '—', detail: [t.typeLabel[a.author_type] ?? a.author_type, extra].filter(Boolean).join(' · ') }
  }
  if (a.attribution === 'pending') return { name: t.pending }
  if (a.attribution === 'before_audit') return { name: t.noAuthor, detail: t.beforeAudit }
  if (kind === 'create') return { name: t.baseline }
  return { name: '—' }
}
