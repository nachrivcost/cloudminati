import { Alert, Box, Button, Center, Divider, Paper, PasswordInput, Stack, TextInput, Title } from '@mantine/core'
import { useState, type FormEvent } from 'react'
import { useAuth } from '../auth'
import { errorMessage } from '../components/errors'
import { LangSwitch } from '../components/LangSwitch'
import { messages } from '../i18n'

const L = messages(
  {
    sso: {
      unavailable: 'Cannot reach the identity provider. Try again later or sign in with a local user.',
      rejected: 'The identity provider identified you, but you do not have access to Cloudminati. Ask an administrator to review your groups.',
      state: 'The sign-in expired or did not start in this browser. Try again.',
      idp: 'The identity provider did not complete the sign-in.',
      disabled: 'Single sign-on is not enabled.',
      failed: 'Single sign-on could not be completed. An administrator can see the reason in the logs.',
    } as Record<string, string>,
    ssoButton: 'Sign in with SSO',
    orLocal: 'or with a local user',
    password: 'Password',
    signIn: 'Sign in',
  },
  {
    sso: {
      unavailable: 'No se puede contactar con el proveedor de identidad. Prueba más tarde o entra con un usuario local.',
      rejected: 'El proveedor de identidad te ha identificado, pero no tienes acceso a Cloudminati. Pide a un administrador que revise tus grupos.',
      state: 'El inicio de sesión ha caducado o no empezó en este navegador. Vuelve a intentarlo.',
      idp: 'El proveedor de identidad no completó el inicio de sesión.',
      disabled: 'El inicio de sesión único no está activado.',
      failed: 'No se pudo completar el inicio de sesión único. Un administrador puede ver el motivo en los logs.',
    },
    ssoButton: 'Entrar con SSO',
    orLocal: 'o con un usuario local',
    password: 'Contraseña',
    signIn: 'Entrar',
  },
)

export function LoginPage() {
  const t = L()
  const { login, sso } = useAuth()
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState(() => {
    const code = new URLSearchParams(window.location.search).get('sso_error')
    return code ? (t.sso[code] ?? t.sso.failed) : ''
  })
  const [busy, setBusy] = useState(false)
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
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
      <Paper withBorder p="xl" w={380}>
        <form onSubmit={submit}>
          <Stack>
            <Title order={3}>Cloudminati</Title>
            {error && <Alert color="red">{error}</Alert>}
            {sso.enabled && (
              <>
                <Button component="a" href="/api/auth/oidc/start">
                  {sso.label || t.ssoButton}
                </Button>
                <Divider label={t.orLocal} labelPosition="center" />
              </>
            )}
            <TextInput label="Email" type="email" autoComplete="username" value={email} onChange={(e) => setEmail(e.currentTarget.value)} required />
            <PasswordInput label={t.password} autoComplete="current-password" value={password} onChange={(e) => setPassword(e.currentTarget.value)} required />
            <Button type="submit" variant={sso.enabled ? 'default' : 'filled'} loading={busy}>
              {t.signIn}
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
