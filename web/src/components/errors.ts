import { notifications } from '@mantine/notifications'
import { APIError } from '../api'

export function errorMessage(e: unknown): string {
  if (e instanceof APIError) return e.message
  if (e instanceof Error) return e.message
  return String(e)
}

export function notifyError(e: unknown) {
  notifications.show({ color: 'red', title: 'Error', message: errorMessage(e) })
}

export function notifyOK(message: string) {
  notifications.show({ color: 'green', message })
}
