import { Button, Modal, Stack, TextInput } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { api, type Overview as Data } from '../api'
import { useIsAdmin } from '../auth'
import { notifyError } from '../components/errors'
import { Overview } from '../components/Overview'
import { PageHeader } from '../components/PageHeader'
import { ago } from '../format'
import { CustomAttributes } from '../components/CustomAttributes'
import { Notes } from '../components/Notes'
import { messages } from '../i18n'

const L = messages(
  {
    projects: (n: number) => (n === 1 ? '1 project' : `${n} projects`),
    accounts: (n: number) => (n === 1 ? '1 account' : `${n} accounts`),
    oldestSync: (ago: string) => ` · oldest sync ${ago}`,
    remove: 'Delete client',
    newProject: 'New project',
    name: 'Name',
    create: 'Create project',
  },
  {
    projects: (n) => `${n} ${n === 1 ? 'proyecto' : 'proyectos'}`,
    accounts: (n) => `${n} ${n === 1 ? 'cuenta' : 'cuentas'}`,
    oldestSync: (ago) => ` · sync más antigua ${ago}`,
    remove: 'Eliminar cliente',
    newProject: 'Nuevo proyecto',
    name: 'Nombre',
    create: 'Crear proyecto',
  },
)

export function ClientPage() {
  const t = L()
  const { id } = useParams()
  const admin = useIsAdmin()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { data } = useQuery({ queryKey: ['overview', 'client', id], queryFn: () => api.get<Data>(`/clients/${id}/overview`) })
  const [projOpen, proj] = useDisclosure()
  const [projName, setProjName] = useState('')

  if (!data) return null
  const name = data.path[data.path.length - 1]?.name ?? ''
  const createProject = async () => {
    try {
      const p = await api.post<{ id: number }>(`/clients/${id}/projects`, { name: projName })
      setProjName('')
      proj.close()
      qc.invalidateQueries({ queryKey: ['overview'] })
      navigate(`/projects/${p.id}`)
    } catch (e) {
      notifyError(e)
    }
  }
  const deleteClient = async () => {
    try {
      await api.del(`/clients/${id}`)
      qc.invalidateQueries({ queryKey: ['overview'] })
      navigate('/clients')
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Stack gap="lg">
      <PageHeader
        path={data.path}
        title={name}
        subtitle={`${t.projects(data.projects)} · ${t.accounts(data.accounts)}${data.health.oldest_sync_at ? t.oldestSync(ago(data.health.oldest_sync_at)) : ''}`}
        actions={
          admin && (
            <>
              {data.projects === 0 && (
                <Button color="red" variant="subtle" onClick={deleteClient}>
                  {t.remove}
                </Button>
              )}
              <Button onClick={proj.open}>{t.newProject}</Button>
            </>
          )
        }
      />
      <Overview d={data} />
      <CustomAttributes level="client" id={id!} />
      <Notes level="client" id={id!} />
      <Modal opened={projOpen} onClose={proj.close} title={t.newProject}>
        <Stack>
          <TextInput label={t.name} value={projName} onChange={(e) => setProjName(e.currentTarget.value)} data-autofocus />
          <Button onClick={createProject} disabled={!projName.trim()}>
            {t.create}
          </Button>
        </Stack>
      </Modal>
    </Stack>
  )
}
