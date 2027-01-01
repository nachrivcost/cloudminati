import { Alert, Box, Button, Center, Code, Paper, PasswordInput, Stack, Text, TextInput, Title } from '@mantine/core'
import { useState, type FormEvent } from 'react'
import { api } from '../api'
import { useAuth } from '../auth'
import { errorMessage } from '../components/errors'
import { LangSwitch } from '../components/LangSwitch'
import { messages } from '../i18n'

const L = messages(
  {
    title: 'First administrator',
    introBefore: 'This instance has no users yet. Copy the one-time token shown in the server log (',
    introAfter: ') and create the administrator account.',
    token: 'Setup token',
    name: 'Name',
    password: 'Password',
    min: 'At least 12 characters',
    create: 'Create administrator',
  },
  {
    title: 'Primer administrador',
    introBefore: 'La instancia aún no tiene usuarios. Copia el token de un solo uso que aparece en el log del servidor (',
    introAfter: ') y crea la cuenta de administrador.',
    token: 'Token de configuración',
    name: 'Nombre',
    password: 'Contraseña',
    min: 'Al menos 12 caracteres',
    create: 'Crear administrador',
  },
)

// First run: create the first administrator with the one-time token from the server logs.
export function SetupPage() {
  const t = L()
  const { login } = useAuth()
  const [token, setToken] = useState('')
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api.post('/auth/setup', { token: token.trim(), email, display_name: name, password })
      await login(email, password)
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Center h="100vh">
      <Stack align="center" gap="md">
      <Paper withBorder p="xl" w={460}>
        <form onSubmit={submit}>
          <Stack>
            <Title order={3}>{t.title}</Title>
            <Text size="sm">
              {t.introBefore}
              <Code>setup_token=…</Code>{t.introAfter}
            </Text>
            {error && <Alert color="red">{error}</Alert>}
            <TextInput label={t.token} value={token} onChange={(e) => setToken(e.currentTarget.value)} required />
            <TextInput label="Email" type="email" value={email} onChange={(e) => setEmail(e.currentTarget.value)} required />
            <TextInput label={t.name} value={name} onChange={(e) => setName(e.currentTarget.value)} />
            <PasswordInput
              label={t.password}
              description={t.min}
              value={password}
              onChange={(e) => setPassword(e.currentTarget.value)}
              required
            />
            <Button type="submit" loading={busy} disabled={password.length < 12}>
              {t.create}
            </Button>
          </Stack>
        </form>
      </Paper>
      <Box w={200}>
        <LangSwitch />
      </Box>
      </Stack>
    </Center>
  )
}
