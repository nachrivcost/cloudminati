import { Button, Modal, PasswordInput, Stack } from '@mantine/core'
import { useState } from 'react'
import { api } from '../api'
import { messages } from '../i18n'
import { notifyError, notifyOK } from './errors'

const L = messages(
  {
    changed: 'Password changed. Your other sessions have been signed out and your MCP tokens revoked.',
    title: 'Change password',
    current: 'Current password',
    next: 'New password',
    min: 'At least 12 characters',
    save: 'Save',
  },
  {
    changed: 'Contraseña cambiada. Las demás sesiones se han cerrado y tus tokens MCP se han revocado.',
    title: 'Cambiar contraseña',
    current: 'Contraseña actual',
    next: 'Nueva contraseña',
    min: 'Al menos 12 caracteres',
    save: 'Guardar',
  },
)

export function ChangePasswordModal({ opened, onClose }: { opened: boolean; onClose: () => void }) {
  const t = L()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async () => {
    setBusy(true)
    try {
      await api.post('/auth/password', { current_password: current, new_password: next })
      notifyOK(t.changed)
      setCurrent('')
      setNext('')
      onClose()
    } catch (e) {
      notifyError(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal opened={opened} onClose={onClose} title={t.title}>
      <Stack>
        <PasswordInput label={t.current} value={current} onChange={(e) => setCurrent(e.currentTarget.value)} />
        <PasswordInput
          label={t.next}
          description={t.min}
          value={next}
          onChange={(e) => setNext(e.currentTarget.value)}
        />
        <Button onClick={submit} loading={busy} disabled={!current || next.length < 12}>
          {t.save}
        </Button>
      </Stack>
    </Modal>
  )
}
