import type { ScopeRef } from './api'

const scopeURL: Record<ScopeRef['scope'], string> = { global: '/', client: '/clients/', project: '/projects/', account: '/accounts/' }

export function scopeLink(ref: Pick<ScopeRef, 'scope' | 'id'>) {
  return ref.scope === 'global' ? '/' : `${scopeURL[ref.scope]}${ref.id}`
}
