import { Anchor, Button, Group, Modal, Stack, Text, Textarea, TextInput } from '@mantine/core'
import { IconExternalLink } from '@tabler/icons-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type DocLink, type Level, type Note } from '../api'
import { useAuth } from '../auth'
import { ago, fmtDate } from '../format'
import { messages } from '../i18n'
import { notifyError } from './errors'

const L = messages(
  {
    title: 'Notes and documentation',
    addLink: 'Add link',
    removeAria: (title: string) => `Remove ${title}`,
    remove: 'remove',
    placeholder: 'Write a note in Markdown: context, contacts, procedures…',
    addNote: 'Add note',
    deletedUser: 'Deleted user',
    edited: (when: string) => ` · edited ${when}`,
    edit: 'Edit',
    del: 'Delete',
    deleteTitle: 'Delete note',
    deleteText: 'The note will be deleted for everyone. This cannot be undone.',
    cancel: 'Cancel',
    editTitle: 'Edit note',
    save: 'Save',
    linkTitle: 'Add documentation link',
    linkName: 'Title',
    add: 'Add',
  },
  {
    title: 'Notas y documentación',
    addLink: 'Añadir enlace',
    removeAria: (title) => `Quitar ${title}`,
    remove: 'quitar',
    placeholder: 'Escribe una nota en Markdown: contexto, contactos, procedimientos…',
    addNote: 'Añadir nota',
    deletedUser: 'Usuario eliminado',
    edited: (when) => ` · editada ${when}`,
    edit: 'Editar',
    del: 'Eliminar',
    deleteTitle: 'Eliminar nota',
    deleteText: 'La nota se borrará para todos. No se puede deshacer.',
    cancel: 'Cancelar',
    editTitle: 'Editar nota',
    save: 'Guardar',
    linkTitle: 'Añadir enlace a documentación',
    linkName: 'Título',
    add: 'Añadir',
  },
)
import { Markdown } from './Markdown'

const paths: Record<Level, string> = { client: 'clients', project: 'projects', account: 'accounts', resource: 'resources' }

// Notes shows the Markdown notes and documentation links of one element.
export function Notes({ level, id }: { level: Level; id: number | string }) {
  const t = L()
  const { user } = useAuth()
  const qc = useQueryClient()
  const base = `/${paths[level]}/${id}`
  const notesKey = ['notes', level, String(id)]
  const linksKey = ['links', level, String(id)]
  const { data: notes = [] } = useQuery({ queryKey: notesKey, queryFn: () => api.get<Note[]>(`${base}/notes`) })
  const { data: links = [] } = useQuery({ queryKey: linksKey, queryFn: () => api.get<DocLink[]>(`${base}/links`) })
  const [draft, setDraft] = useState('')
  const [editing, setEditing] = useState<Note | null>(null)
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<Note | null>(null)
  const canChange = (owner: number | null) => user?.role === 'admin' || (owner !== null && owner === user?.id)
  const reload = () => {
    qc.invalidateQueries({ queryKey: notesKey })
    qc.invalidateQueries({ queryKey: linksKey })
  }
  const act = async (fn: () => Promise<unknown>) => {
    try {
      await fn()
      reload()
      return true
    } catch (e) {
      notifyError(e)
      return false
    }
  }
  return (
    <section className="cm-panel">
      <h2 className="cm-panel-title">
        {t.title}
        <small>
          <Anchor component="button" size="xs" onClick={() => setAdding(true)}>{t.addLink}</Anchor>
        </small>
      </h2>
      {links.length > 0 && (
        <Group gap="lg" mb="md">
          {links.map((l) => (
            <Group key={l.id} gap={6} wrap="nowrap">
              <Anchor href={l.url} target="_blank" rel="noopener noreferrer" size="sm" title={l.url}>
                <IconExternalLink size={13} style={{ verticalAlign: -2, marginRight: 4 }} />
                {l.title}
              </Anchor>
              {canChange(l.created_by_id) && (
                <Anchor component="button" size="xs" c="dimmed" aria-label={t.removeAria(l.title)} onClick={() => act(() => api.del(`/links/${l.id}`))}>
                  {t.remove}
                </Anchor>
              )}
            </Group>
          ))}
        </Group>
      )}
      <Stack gap="xs" mb={notes.length ? 'md' : 0}>
        <Textarea
          placeholder={t.placeholder}
          autosize
          minRows={2}
          maxRows={12}
          maxLength={20000}
          value={draft}
          onChange={(e) => setDraft(e.currentTarget.value)}
        />
        <Group justify="flex-end">
          <Button size="xs" disabled={!draft.trim()} onClick={async () => (await act(() => api.post(`${base}/notes`, { body: draft }))) && setDraft('')}>
            {t.addNote}
          </Button>
        </Group>
      </Stack>
      {notes.map((n) => (
        <article key={n.id} className="cm-note">
          <Markdown>{n.body}</Markdown>
          <Group justify="space-between" gap="xs">
            <Text size="xs" c="dimmed" title={fmtDate(n.created_at)}>
              {n.author ?? t.deletedUser} · {fmtDate(n.created_at)} ({ago(n.created_at)})
              {n.updated_at !== n.created_at && t.edited(ago(n.updated_at))}
            </Text>
            {canChange(n.author_id) && (
              <Group gap="sm">
                <Anchor component="button" size="xs" onClick={() => setEditing(n)}>{t.edit}</Anchor>
                <Anchor component="button" size="xs" c="red" onClick={() => setRemoving(n)}>
                  {t.del}
                </Anchor>
              </Group>
            )}
          </Group>
        </article>
      ))}
      {editing && (
        <EditNote
          note={editing}
          onClose={() => setEditing(null)}
          onSave={async (body) => (await act(() => api.patch(`/notes/${editing.id}`, { body }))) && setEditing(null)}
        />
      )}
      <Modal opened={removing !== null} onClose={() => setRemoving(null)} title={t.deleteTitle}>
        <Stack>
          <Text size="sm">{t.deleteText}</Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={() => setRemoving(null)}>{t.cancel}</Button>
            <Button color="red" onClick={async () => removing && (await act(() => api.del(`/notes/${removing.id}`))) && setRemoving(null)}>{t.del}</Button>
          </Group>
        </Stack>
      </Modal>
      {adding && <AddLink onClose={() => setAdding(false)} onSave={async (title, url) => (await act(() => api.post(`${base}/links`, { title, url }))) && setAdding(false)} />}
    </section>
  )
}

function EditNote({ note, onClose, onSave }: { note: Note; onClose: () => void; onSave: (body: string) => void }) {
  const t = L()
  const [body, setBody] = useState(note.body)
  return (
    <Modal opened onClose={onClose} title={t.editTitle} size="lg">
      <Stack>
        <Textarea autosize minRows={4} maxRows={20} maxLength={20000} value={body} onChange={(e) => setBody(e.currentTarget.value)} data-autofocus />
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>{t.cancel}</Button>
          <Button disabled={!body.trim()} onClick={() => onSave(body)}>{t.save}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}

function AddLink({ onClose, onSave }: { onClose: () => void; onSave: (title: string, url: string) => void }) {
  const t = L()
  const [title, setTitle] = useState('')
  const [url, setURL] = useState('')
  const valid = title.trim() !== '' && /^https?:\/\/\S+/i.test(url.trim())
  return (
    <Modal opened onClose={onClose} title={t.linkTitle}>
      <Stack>
        <TextInput label={t.linkName} maxLength={200} value={title} onChange={(e) => setTitle(e.currentTarget.value)} data-autofocus />
        <TextInput label="URL" placeholder="https://" value={url} onChange={(e) => setURL(e.currentTarget.value)} />
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>{t.cancel}</Button>
          <Button disabled={!valid} onClick={() => onSave(title, url)}>{t.add}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}
