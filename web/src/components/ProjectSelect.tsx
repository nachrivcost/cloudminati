import { Select } from '@mantine/core'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api'
import { messages } from '../i18n'

const L = messages({ placeholder: 'Choose client and project' }, { placeholder: 'Elige cliente y proyecto' })

type ProjectRow = { id: number; name: string; client_id: number; client_name: string }

// Projects grouped by client, for assigning and moving accounts.
export function ProjectSelect(props: { label: string; value: string | null; onChange: (v: string | null) => void }) {
  const t = L()
  const { data = [] } = useQuery({ queryKey: ['all-projects'], queryFn: () => api.get<ProjectRow[]>('/projects') })
  const groups = new Map<string, { value: string; label: string }[]>()
  for (const p of data) {
    const items = groups.get(p.client_name) ?? []
    items.push({ value: String(p.id), label: p.name })
    groups.set(p.client_name, items)
  }
  return (
    <Select
      label={props.label}
      placeholder={t.placeholder}
      searchable
      data={[...groups.entries()].map(([group, items]) => ({ group, items }))}
      value={props.value}
      onChange={props.onChange}
    />
  )
}
