import { Anchor, Button, Checkbox, Group, Modal, MultiSelect, NumberInput, SegmentedControl, Select, Stack, Text, Textarea, TextInput } from '@mantine/core'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, type AttributeValue, type Level } from '../api'
import { formatValue } from '../attributes'
import { useIsAdmin } from '../auth'
import { ago } from '../format'
import { lang, messages } from '../i18n'
import { notifyError } from './errors'

const L = messages(
  {
    title: 'Custom attributes',
    manage: 'Manage attributes',
    none: 'No attribute applies to this level.',
    noValue: 'No value',
    editAria: (name: string) => `Edit ${name}`,
    edit: 'Edit',
    yes: 'Yes',
    no: 'No',
    cancel: 'Cancel',
    save: 'Save',
    searchTitle: 'Search everything with this value',
  },
  {
    title: 'Atributos personalizados',
    manage: 'Gestionar atributos',
    none: 'Ningún atributo se aplica a este nivel.',
    noValue: 'Sin valor',
    editAria: (name) => `Editar ${name}`,
    edit: 'Editar',
    yes: 'Sí',
    no: 'No',
    cancel: 'Cancelar',
    save: 'Guardar',
    searchTitle: 'Buscar todo lo que tiene este valor',
  },
)

const paths: Record<Level, string> = { client: 'clients', project: 'projects', account: 'accounts', resource: 'resources' }

// CustomAttributes shows and edits the custom attributes of one element.
export function CustomAttributes({ level, id }: { level: Level; id: number | string }) {
  const t = L()
  const admin = useIsAdmin()
  const qc = useQueryClient()
  const key = ['attributes', level, String(id)]
  const base = `/${paths[level]}/${id}/attributes`
  const { data } = useQuery({ queryKey: key, queryFn: () => api.get<AttributeValue[]>(base) })
  const [editing, setEditing] = useState<AttributeValue | null>(null)

  if (!data || (data.length === 0 && !admin)) return null
  const save = async (v: AttributeValue, value: AttributeValue['value']) => {
    try {
      const out = await api.put<AttributeValue[]>(`${base}/${v.definition.id}`, { value })
      qc.setQueryData(key, out)
      qc.invalidateQueries({ queryKey: ['attribute-definitions'] })
      setEditing(null)
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <section className="cm-panel">
      <h2 className="cm-panel-title">
        {t.title}
        {admin && (
          <small>
            <Anchor component={Link} to="/attributes" size="xs">{t.manage}</Anchor>
          </small>
        )}
      </h2>
      {data.length === 0 && <p className="cm-empty">{t.none}</p>}
      {data.map((v) => (
        <div className="cm-list-row" key={v.definition.id}>
          <span>{v.definition.name}</span>
          <span style={{ display: 'flex', gap: 12, alignItems: 'center', minWidth: 0, textAlign: 'right' }}>
            <span style={{ minWidth: 0, overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>
              {v.value === null ? <Text span c="dimmed" size="sm">{t.noValue}</Text> : <SearchLinks v={v} />}
              {v.updated_at && (
                <small title={v.updated_by ?? undefined}>
                  {v.updated_by ? `${v.updated_by}, ` : ''}
                  {ago(v.updated_at)}
                </small>
              )}
            </span>
            <Anchor size="xs" component="button" onClick={() => setEditing(v)} aria-label={t.editAria(v.definition.name)}>
              {t.edit}
            </Anchor>
          </span>
        </div>
      ))}
      {editing && <EditValue v={editing} onClose={() => setEditing(null)} onSave={(value) => save(editing, value)} />}
    </section>
  )
}

function EditValue({ v, onClose, onSave }: { v: AttributeValue; onClose: () => void; onSave: (value: AttributeValue['value']) => void }) {
  const t = L()
  const d = v.definition
  const [value, setValue] = useState<AttributeValue['value']>(v.value)
  let input
  switch (d.type) {
    case 'bool':
      input = (
        <SegmentedControl
          value={value === null ? '' : String(value)}
          onChange={(x) => setValue(x === '' ? null : x === 'true')}
          data={[
            { value: 'true', label: t.yes },
            { value: 'false', label: t.no },
            { value: '', label: t.noValue },
          ]}
        />
      )
      break
    case 'text':
      input = <Textarea autosize minRows={2} maxLength={2000} value={(value as string) ?? ''} onChange={(e) => setValue(e.currentTarget.value)} data-autofocus />
      break
    case 'number':
      input = (
        <NumberInput
          decimalSeparator={lang() === 'es' ? ',' : '.'}
          thousandSeparator={lang() === 'es' ? '.' : ','}
          value={value === null ? '' : (value as number)}
          onChange={(x) => setValue(x === '' ? null : Number(x))}
          data-autofocus
        />
      )
      break
    case 'date':
      input = <TextInput type="date" value={(value as string) ?? ''} onChange={(e) => setValue(e.currentTarget.value || null)} data-autofocus />
      break
    case 'enum':
      input = <Select data={d.options} value={(value as string) ?? null} onChange={(x) => setValue(x)} clearable placeholder={t.noValue} />
      break
    case 'multi_enum':
      input =
        d.options.length <= 8 ? (
          <Checkbox.Group value={(value as string[]) ?? []} onChange={(x) => setValue(x.length ? x : null)}>
            <Stack gap={6}>
              {d.options.map((o) => <Checkbox key={o} value={o} label={o} />)}
            </Stack>
          </Checkbox.Group>
        ) : (
          <MultiSelect data={d.options} value={(value as string[]) ?? []} onChange={(x) => setValue(x.length ? x : null)} searchable clearable />
        )
  }
  return (
    <Modal opened onClose={onClose} title={d.name}>
      <Stack>
        {input}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>{t.cancel}</Button>
          <Button onClick={() => onSave(value)}>{t.save}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}

// SearchLinks shows the value linked to a search of every element with it.
function SearchLinks({ v }: { v: AttributeValue }) {
  const t = L()
  const d = v.definition
  const link = (value: string, label: string) => (
    <Link key={value} className="cm-link" to={`/search?q=${encodeURIComponent(`attr:"${d.name}=${value}"`)}`} title={t.searchTitle}>
      {label}
    </Link>
  )
  if (Array.isArray(v.value)) {
    return v.value.flatMap((o, i) => (i === 0 ? [link(o, o)] : [', ', link(o, o)]))
  }
  if (d.type === 'text') return formatValue(d.type, v.value)
  return link(String(v.value), formatValue(d.type, v.value))
}
