import { Alert, Button, Card, Group, List, Modal, NumberInput, SimpleGrid, Stack, Text, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type Retention, type RetentionPolicy } from '../api'
import { notifyError, notifyOK } from '../components/errors'
import { ago, fmtDate } from '../format'
import { messages } from '../i18n'

const L = messages(
  {
    days: (n: number) => (n === 0 ? 'forever' : n === 1 ? '1 day' : `${n} days`),
    deletedResources: 'Deleted resources',
    deletedHelp: 'Days they are kept after they disappear, with their history',
    daysSuffix: ' days',
    changeEvents: 'Change events',
    eventsHelp: 'Days of history for all resources',
    saved: 'Policy saved',
    running: 'Cleanup in progress',
    title: 'Retention',
    autoPolicy: 'Automatic policy',
    autoHelp: (res: string, ev: string) => `Applied once a day. 0 keeps the data forever. Default: deleted resources ${res}, events ${ev}.`,
    save: 'Save',
    manualTitle: 'Manual cleanup',
    manualHelp: 'Deletes now, without changing the policy, whatever is older than these days.',
    cleanNow: 'Clean up now',
    lastRun: 'Last run',
    inProgress: 'A cleanup is in progress.',
    neverRun: 'It has not run yet.',
    manual: 'manual',
    automatic: 'automatic',
    lastPolicy: (res: string, ev: string) => `deleted resources ${res}, events ${ev}`,
    deletedCount: (n: number) => `${n} deleted resources removed`,
    eventsCount: (n: number) => `${n} change events removed one by one`,
    noMonths: 'No full month removed',
    months: (list: string) => `Full months removed: ${list}`,
    busy: (n: number) => `${n} months could not be removed because queries were running; they are retried on the next run.`,
    confirm: (res: number, ev: number, days: (n: number) => string) =>
      `This will permanently delete${res > 0 ? ` deleted resources older than ${days(res)}` : ''}${res > 0 && ev > 0 ? ' and' : ''}${ev > 0 ? ` change events older than ${days(ev)}` : ''}${res === 0 && ev === 0 ? ' nothing: both values are 0' : ''}. This cannot be undone.`,
    cancel: 'Cancel',
    del: 'Delete',
  },
  {
    days: (n) => (n === 0 ? 'siempre' : n === 1 ? '1 día' : `${n} días`),
    deletedResources: 'Recursos eliminados',
    deletedHelp: 'Días que se conservan tras desaparecer, con su histórico',
    daysSuffix: ' días',
    changeEvents: 'Eventos de cambio',
    eventsHelp: 'Días de histórico de todos los recursos',
    saved: 'Política guardada',
    running: 'Limpieza en curso',
    title: 'Retención',
    autoPolicy: 'Política automática',
    autoHelp: (res, ev) => `Se aplica una vez al día. 0 conserva los datos siempre. Por defecto: recursos eliminados ${res}, eventos ${ev}.`,
    save: 'Guardar',
    manualTitle: 'Limpieza manual',
    manualHelp: 'Borra ahora, sin cambiar la política, lo que supere estos días.',
    cleanNow: 'Limpiar ahora',
    lastRun: 'Última ejecución',
    inProgress: 'Hay una limpieza en curso.',
    neverRun: 'Todavía no se ha ejecutado.',
    manual: 'manual',
    automatic: 'automática',
    lastPolicy: (res, ev) => `recursos eliminados ${res}, eventos ${ev}`,
    deletedCount: (n) => `${n} recursos eliminados borrados`,
    eventsCount: (n) => `${n} eventos de cambio borrados uno a uno`,
    noMonths: 'Ningún mes completo borrado',
    months: (list) => `Meses completos borrados: ${list}`,
    busy: (n) => `${n} meses no se pudieron borrar porque había consultas en curso; se reintentan en la siguiente ejecución.`,
    confirm: (res, ev, days) =>
      `Se borrarán definitivamente${res > 0 ? ` los recursos eliminados hace más de ${days(res)}` : ''}${res > 0 && ev > 0 ? ' y' : ''}${ev > 0 ? ` los eventos de cambio de hace más de ${days(ev)}` : ''}${res === 0 && ev === 0 ? ' nada: los dos valores son 0' : ''}. No se puede deshacer.`,
    cancel: 'Cancelar',
    del: 'Borrar',
  },
)

function PolicyFields({ value, onChange, max }: { value: RetentionPolicy; onChange: (p: RetentionPolicy) => void; max: number }) {
  const t = L()
  return (
    <SimpleGrid cols={{ base: 1, sm: 2 }}>
      <NumberInput
        label={t.deletedResources}
        description={t.deletedHelp}
        suffix={t.daysSuffix}
        min={0}
        max={max}
        allowDecimal={false}
        value={value.deleted_resource_days}
        onChange={(v) => onChange({ ...value, deleted_resource_days: Number(v) || 0 })}
      />
      <NumberInput
        label={t.changeEvents}
        description={t.eventsHelp}
        suffix={t.daysSuffix}
        min={0}
        max={max}
        allowDecimal={false}
        value={value.change_event_days}
        onChange={(v) => onChange({ ...value, change_event_days: Number(v) || 0 })}
      />
    </SimpleGrid>
  )
}

export function RetentionPage() {
  const { data } = useQuery({
    queryKey: ['retention'],
    queryFn: () => api.get<Retention>('/retention'),
    refetchInterval: (q) => (q.state.data?.running ? 3000 : false),
  })
  return data ? <RetentionForm data={data} /> : null
}

function RetentionForm({ data }: { data: Retention }) {
  const t = L()
  const days = t.days
  const qc = useQueryClient()
  const [policy, setPolicy] = useState(data.policy)
  const [manual, setManual] = useState(data.policy)
  const [confirm, { open, close }] = useDisclosure()
  const reload = () => qc.invalidateQueries({ queryKey: ['retention'] })
  const save = async () => {
    try {
      await api.put('/retention', policy)
      notifyOK(t.saved)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const run = async () => {
    try {
      await api.post('/retention/run', manual)
      close()
      notifyOK(t.running)
      reload()
    } catch (e) {
      notifyError(e)
    }
  }
  const last = data.last_run
  const changed = policy.deleted_resource_days !== data.policy.deleted_resource_days || policy.change_event_days !== data.policy.change_event_days
  return (
    <Stack>
      <Title order={2}>{t.title}</Title>
      <Card withBorder>
        <Stack>
          <div>
            <Text fw={600}>{t.autoPolicy}</Text>
            <Text size="sm" c="dimmed">
              {t.autoHelp(days(data.default.deleted_resource_days), days(data.default.change_event_days))}
            </Text>
          </div>
          <PolicyFields value={policy} onChange={setPolicy} max={data.max_days} />
          <Group>
            <Button onClick={save} disabled={!changed}>{t.save}</Button>
          </Group>
        </Stack>
      </Card>
      <Card withBorder>
        <Stack>
          <div>
            <Text fw={600}>{t.manualTitle}</Text>
            <Text size="sm" c="dimmed">{t.manualHelp}</Text>
          </div>
          <PolicyFields value={manual} onChange={setManual} max={data.max_days} />
          <Group>
            <Button color="red" variant="light" onClick={open} loading={data.running}>{t.cleanNow}</Button>
          </Group>
        </Stack>
      </Card>
      <Card withBorder>
        <Stack gap={6}>
          <Text fw={600}>{t.lastRun}</Text>
          {data.running && <Text size="sm">{t.inProgress}</Text>}
          {!last && <Text size="sm" c="dimmed">{t.neverRun}</Text>}
          {last && (
            <>
              <Text size="sm">
                {fmtDate(last.at)} ({ago(last.at)}) · {last.manual ? t.manual : t.automatic} ·{' '}
                {t.lastPolicy(days(last.policy.deleted_resource_days), days(last.policy.change_event_days))}
              </Text>
              <List size="sm">
                <List.Item>{t.deletedCount(last.deleted_resources)}</List.Item>
                <List.Item>{t.eventsCount(last.change_events)}</List.Item>
                <List.Item>
                  {last.dropped_partitions.length === 0 ? t.noMonths : t.months(last.dropped_partitions.map((p) => p.slice(-6, -2) + '-' + p.slice(-2)).join(', '))}
                </List.Item>
              </List>
              {last.busy_partitions.length > 0 && (
                <Alert color="yellow" variant="light">
                  {t.busy(last.busy_partitions.length)}
                </Alert>
              )}
            </>
          )}
        </Stack>
      </Card>
      <Modal opened={confirm} onClose={close} title={t.cleanNow}>
        <Stack>
          <Text size="sm">
            {t.confirm(manual.deleted_resource_days, manual.change_event_days, days)}
          </Text>
          <Group justify="flex-end">
            <Button variant="default" onClick={close}>{t.cancel}</Button>
            <Button color="red" onClick={run} disabled={manual.deleted_resource_days === 0 && manual.change_event_days === 0}>{t.del}</Button>
          </Group>
        </Stack>
      </Modal>
    </Stack>
  )
}
