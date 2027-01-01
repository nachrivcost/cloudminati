import { Button, Checkbox, Group, Modal, Select, Stack, TagsInput, Text, TextInput, Title } from '@mantine/core'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type AttributeDefinition, type AttributeType, type Level } from '../api'
import { isList, levelLabel, levels, typeLabel } from '../attributes'
import { notifyError, notifyOK } from '../components/errors'
import { messages } from '../i18n'

const L = messages(
  {
    updated: 'Attribute updated',
    created: 'Attribute created',
    title: 'Custom attributes',
    intro: 'Your own data that users assign to clients, projects, accounts or resources. A value is not inherited by lower levels.',
    newAttr: 'New attribute',
    empty: 'No attributes yet. Create one, for example “CMS” of type yes / no for resources.',
    name: 'Name',
    type: 'Type',
    levels: 'Levels',
    values: 'Values',
    edit: 'Edit',
    del: 'Delete',
    deleteTitle: 'Delete attribute',
    deleteText: (name: string, n: number) =>
      `“${name}”${n > 0 ? ` and its ${n} ${n === 1 ? 'assigned value' : 'assigned values'}` : ''} will be deleted. This cannot be undone.`,
    cancel: 'Cancel',
    editTitle: (name: string) => `Edit “${name}”`,
    typeFixed: 'The type cannot be changed.',
    options: 'Options',
    optionsHelp: 'Type each option and press Enter.',
    appliesTo: 'Applies to',
    removeHint: 'To remove a level or an option with assigned values, delete those values first.',
    save: 'Save',
    create: 'Create',
  },
  {
    updated: 'Atributo actualizado',
    created: 'Atributo creado',
    title: 'Atributos personalizados',
    intro: 'Datos propios que los usuarios asignan a clientes, proyectos, cuentas o recursos. Un valor no se hereda en los niveles inferiores.',
    newAttr: 'Nuevo atributo',
    empty: 'Todavía no hay atributos. Crea uno, por ejemplo «CMS» de tipo sí / no para recursos.',
    name: 'Nombre',
    type: 'Tipo',
    levels: 'Niveles',
    values: 'Valores',
    edit: 'Editar',
    del: 'Eliminar',
    deleteTitle: 'Eliminar atributo',
    deleteText: (name, n) => `Se eliminará «${name}»${n > 0 ? ` y sus ${n} ${n === 1 ? 'valor asignado' : 'valores asignados'}` : ''}. No se puede deshacer.`,
    cancel: 'Cancelar',
    editTitle: (name) => `Editar «${name}»`,
    typeFixed: 'El tipo no se puede cambiar.',
    options: 'Opciones',
    optionsHelp: 'Escribe cada opción y pulsa Intro.',
    appliesTo: 'Se aplica a',
    removeHint: 'Para quitar un nivel o una opción con valores asignados, borra antes esos valores.',
    save: 'Guardar',
    create: 'Crear',
  },
)

type Draft = { id?: number; name: string; type: AttributeType; levels: Level[]; options: string[]; value_count: number }

const empty: Draft = { name: '', type: 'bool', levels: ['resource'], options: [], value_count: 0 }

// AttributesPage lets administrators define custom attributes.
export function AttributesPage() {
  const t = L()
  const qc = useQueryClient()
  const { data = [] } = useQuery({ queryKey: ['attribute-definitions'], queryFn: () => api.get<AttributeDefinition[]>('/attributes') })
  const [draft, setDraft] = useState<Draft | null>(null)
  const [deleting, setDeleting] = useState<AttributeDefinition | null>(null)
  const reload = () => {
    qc.invalidateQueries({ queryKey: ['attribute-definitions'] })
    qc.invalidateQueries({ queryKey: ['attributes'] })
  }
  const save = async (d: Draft) => {
    const body = { name: d.name, type: d.type, levels: d.levels, options: isList(d) ? d.options : [] }
    try {
      if (d.id) await api.patch(`/attributes/${d.id}`, body)
      else await api.post('/attributes', body)
      setDraft(null)
      notifyOK(d.id ? t.updated : t.created)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const remove = async (d: AttributeDefinition) => {
    try {
      await api.del(`/attributes/${d.id}`)
      setDeleting(null)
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
          <Text size="sm" c="dimmed">{t.intro}</Text>
        </div>
        <Button onClick={() => setDraft({ ...empty })}>{t.newAttr}</Button>
      </Group>
      <section className="cm-panel">
        {data.length === 0 ? (
          <p className="cm-empty">{t.empty}</p>
        ) : (
          <table className="cm-table">
            <thead>
              <tr>
                <th>{t.name}</th>
                <th>{t.type}</th>
                <th>{t.levels}</th>
                <th className="num">{t.values}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {data.map((d) => (
                <tr key={d.id}>
                  <td>
                    {d.name}
                    {isList(d) && <small>{d.options.join(' · ')}</small>}
                  </td>
                  <td>{typeLabel[d.type]}</td>
                  <td>{levels.filter((l) => d.levels.includes(l)).map((l) => levelLabel[l]).join(', ')}</td>
                  <td className="num">{d.value_count}</td>
                  <td className="num" style={{ whiteSpace: 'nowrap' }}>
                    <Button size="xs" variant="subtle" onClick={() => setDraft({ ...d })}>{t.edit}</Button>
                    <Button size="xs" variant="subtle" color="red" onClick={() => setDeleting(d)}>{t.del}</Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
      {draft && <DefinitionForm draft={draft} onClose={() => setDraft(null)} onSave={save} />}
      <Modal opened={deleting !== null} onClose={() => setDeleting(null)} title={t.deleteTitle}>
        {deleting && (
          <Stack>
            <Text size="sm">
              {t.deleteText(deleting.name, deleting.value_count)}
            </Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={() => setDeleting(null)}>{t.cancel}</Button>
              <Button color="red" onClick={() => remove(deleting)}>{t.del}</Button>
            </Group>
          </Stack>
        )}
      </Modal>
    </Stack>
  )
}

function DefinitionForm({ draft, onClose, onSave }: { draft: Draft; onClose: () => void; onSave: (d: Draft) => void }) {
  const t = L()
  const [d, setD] = useState(draft)
  const editing = d.id !== undefined
  const valid = d.name.trim() !== '' && d.levels.length > 0 && (!isList(d) || d.options.length > 0)
  return (
    <Modal opened onClose={onClose} title={editing ? t.editTitle(draft.name) : t.newAttr}>
      <Stack>
        <TextInput label={t.name} maxLength={100} value={d.name} onChange={(e) => setD({ ...d, name: e.currentTarget.value })} data-autofocus />
        <Select
          label={t.type}
          description={editing ? t.typeFixed : undefined}
          disabled={editing}
          allowDeselect={false}
          data={(Object.keys(typeLabel) as AttributeType[]).map((ty) => ({ value: ty, label: typeLabel[ty] }))}
          value={d.type}
          onChange={(ty) => ty && setD({ ...d, type: ty as AttributeType })}
        />
        {isList(d) && (
          <TagsInput
            label={t.options}
            description={t.optionsHelp}
            value={d.options}
            onChange={(options) => setD({ ...d, options })}
            maxTags={100}
          />
        )}
        <Checkbox.Group label={t.appliesTo} value={d.levels} onChange={(ls) => setD({ ...d, levels: ls as Level[] })}>
          <Group mt={6}>
            {levels.map((l) => <Checkbox key={l} value={l} label={levelLabel[l]} />)}
          </Group>
        </Checkbox.Group>
        {editing && d.value_count > 0 && (
          <Text size="xs" c="dimmed">{t.removeHint}</Text>
        )}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>{t.cancel}</Button>
          <Button onClick={() => onSave(d)} disabled={!valid}>{editing ? t.save : t.create}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}
