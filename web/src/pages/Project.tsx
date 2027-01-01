import { Button, Stack } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate, useParams } from 'react-router'
import { api, type Overview as Data } from '../api'
import { useIsAdmin } from '../auth'
import { AddAccountModal } from '../components/AddAccount'
import { notifyError } from '../components/errors'
import { Overview } from '../components/Overview'
import { PageHeader } from '../components/PageHeader'
import { scopeLink } from '../scope'
import { ago } from '../format'
import { CustomAttributes } from '../components/CustomAttributes'
import { Notes } from '../components/Notes'
import { messages } from '../i18n'

const L = messages(
  {
    subtitle: (client: string, n: number) => `Project of ${client} · ${n === 1 ? '1 account' : `${n} accounts`}`,
    oldestSync: (ago: string) => ` · oldest sync ${ago}`,
    remove: 'Delete project',
    link: 'Link account',
  },
  {
    subtitle: (client, n) => `Proyecto de ${client} · ${n} ${n === 1 ? 'cuenta' : 'cuentas'}`,
    oldestSync: (ago) => ` · sync más antigua ${ago}`,
    remove: 'Eliminar proyecto',
    link: 'Vincular cuenta',
  },
)

export function ProjectPage() {
  const t = L()
  const { id } = useParams()
  const admin = useIsAdmin()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { data } = useQuery({ queryKey: ['overview', 'project', id], queryFn: () => api.get<Data>(`/projects/${id}/overview`) })
  const [addOpen, add] = useDisclosure()

  if (!data) return null
  const name = data.path[data.path.length - 1]?.name ?? ''
  const client = data.path.find((p) => p.scope === 'client')
  const remove = async () => {
    try {
      await api.del(`/projects/${id}`)
      qc.invalidateQueries({ queryKey: ['overview'] })
      navigate(client ? scopeLink(client) : '/clients')
    } catch (e) {
      notifyError(e)
    }
  }
  const close = () => {
    add.close()
    qc.invalidateQueries({ queryKey: ['overview'] })
  }
  return (
    <Stack gap="lg">
      <PageHeader
        path={data.path}
        title={name}
        subtitle={`${t.subtitle(client?.name ?? '', data.accounts)}${data.health.oldest_sync_at ? t.oldestSync(ago(data.health.oldest_sync_at)) : ''}`}
        actions={
          admin && (
            <>
              {data.accounts === 0 && (
                <Button color="red" variant="subtle" onClick={remove}>
                  {t.remove}
                </Button>
              )}
              <Button onClick={add.open}>{t.link}</Button>
            </>
          )
        }
      />
      <Overview d={data} />
      <CustomAttributes level="project" id={id!} />
      <Notes level="project" id={id!} />
      <AddAccountModal projectId={addOpen ? Number(id) : null} opened={addOpen} onClose={close} />
    </Stack>
  )
}
