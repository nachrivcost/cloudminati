import type { AttributeDefinition, AttributeType, AttributeValue, Level } from './api'
import { messages, num } from './i18n'

const L = messages(
  {
    type: { bool: 'Yes / no', text: 'Text', number: 'Number', date: 'Date', enum: 'List (one option)', multi_enum: 'List (several options)' },
    level: { client: 'Client', project: 'Project', account: 'Account', resource: 'Resource' },
    yes: 'Yes',
    no: 'No',
  },
  {
    type: { bool: 'Sí / no', text: 'Texto', number: 'Número', date: 'Fecha', enum: 'Lista (una opción)', multi_enum: 'Lista (varias opciones)' },
    level: { client: 'Cliente', project: 'Proyecto', account: 'Cuenta', resource: 'Recurso' },
    yes: 'Sí',
    no: 'No',
  },
)

export const typeLabel: Record<AttributeType, string> = {
  get bool() { return L().type.bool },
  get text() { return L().type.text },
  get number() { return L().type.number },
  get date() { return L().type.date },
  get enum() { return L().type.enum },
  get multi_enum() { return L().type.multi_enum },
}

export const levelLabel: Record<Level, string> = {
  get client() { return L().level.client },
  get project() { return L().level.project },
  get account() { return L().level.account },
  get resource() { return L().level.resource },
}

export const levels: Level[] = ['client', 'project', 'account', 'resource']

export function isList(d: Pick<AttributeDefinition, 'type'>) {
  return d.type === 'enum' || d.type === 'multi_enum'
}

export function formatValue(type: AttributeType, v: AttributeValue['value']): string {
  if (v === null) return '—'
  if (v === true) return L().yes
  if (v === false) return L().no
  if (Array.isArray(v)) return v.join(', ')
  if (type === 'number' && typeof v === 'number') return num(v, { maximumFractionDigits: 20 })
  if (type === 'date' && typeof v === 'string') {
    const [y, m, d] = v.split('-')
    return `${d}/${m}/${y}`
  }
  return String(v)
}
