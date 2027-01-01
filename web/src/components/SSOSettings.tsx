import { Alert, Button, Code, Group, Modal, PasswordInput, Select, Stack, Switch, TagsInput, Text, TextInput } from '@mantine/core'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type OIDCSettings } from '../api'
import { useAuth } from '../auth'
import { messages } from '../i18n'
import { notifyError, notifyOK } from './errors'

const L = messages(
  {
    saved: 'SSO settings saved',
    title: 'Single sign-on (OIDC)',
    enabledWith: 'Enabled with ',
    admins: '. Administrators: ',
    users: '. Users:',
    noGroup: 'no group',
    restUser: '; everyone else signs in as a user.',
    restNone: '; everyone else cannot sign in.',
    disabled: 'Disabled. Users sign in with email and password.',
    localStill: 'Local users can still sign in even if the identity provider does not respond.',
    configure: 'Configure',
    enabled: 'Enabled',
    issuer: 'Issuer',
    test: 'Test',
    issuerOK: 'The issuer responds and its configuration is valid.',
    secretKept: 'One is saved and encrypted; leave this empty to keep it.',
    secretPublic: 'Empty if the client is public (PKCE only).',
    clearSecret: 'Delete the saved secret',
    publicURL: 'Cloudminati public URL',
    redirect: 'Register this redirect URI with the provider: ',
    openidAlways: 'openid is always added. Dex needs groups to send the groups; Google does not have that scope.',
    groupsClaim: 'Groups claim',
    adminGroups: 'Groups with the Administrator role',
    userGroups: 'Groups with the User role',
    others: 'Users in none of those groups',
    noEntry: 'Cannot sign in',
    asUser: 'Sign in as User',
    buttonText: 'Button text',
    buttonPlaceholder: 'Sign in with SSO',
    roleNote: 'The role is recalculated from the groups at each sign-in. A new user is created on their first sign-in; if their email already belongs to a local user, the sign-in is rejected.',
    cancel: 'Cancel',
    save: 'Save',
  },
  {
    saved: 'Configuración de SSO guardada',
    title: 'Inicio de sesión único (OIDC)',
    enabledWith: 'Activado con ',
    admins: '. Administradores: ',
    users: '. Usuarios:',
    noGroup: 'ningún grupo',
    restUser: '; el resto entra como usuario.',
    restNone: '; el resto no entra.',
    disabled: 'Desactivado. Los usuarios entran con email y contraseña.',
    localStill: 'Los usuarios locales siguen pudiendo entrar aunque el proveedor de identidad no responda.',
    configure: 'Configurar',
    enabled: 'Activado',
    issuer: 'Emisor (issuer)',
    test: 'Probar',
    issuerOK: 'El emisor responde y su configuración es válida.',
    secretKept: 'Hay uno guardado y cifrado; déjalo vacío para conservarlo.',
    secretPublic: 'Vacío si el cliente es público (solo PKCE).',
    clearSecret: 'Borrar el secreto guardado',
    publicURL: 'URL pública de Cloudminati',
    redirect: 'Registra en el proveedor esta URL de redirección: ',
    openidAlways: 'openid se añade siempre. Dex necesita groups para enviar los grupos; Google no tiene ese scope.',
    groupsClaim: 'Claim de grupos',
    adminGroups: 'Grupos con rol Administrador',
    userGroups: 'Grupos con rol Usuario',
    others: 'Usuarios que no están en ninguno de esos grupos',
    noEntry: 'No entran',
    asUser: 'Entran como Usuario',
    buttonText: 'Texto del botón',
    buttonPlaceholder: 'Entrar con SSO',
    roleNote: 'El rol se recalcula con los grupos en cada inicio de sesión. Un usuario nuevo se crea al entrar por primera vez; si su email ya es de un usuario local, se rechaza.',
    cancel: 'Cancelar',
    save: 'Guardar',
  },
)

type Draft = OIDCSettings & { client_secret: string; clear_secret: boolean }

// SSOSettings shows and edits the OpenID Connect configuration.
export function SSOSettings() {
  const t = L()
  const qc = useQueryClient()
  const { refresh } = useAuth()
  const { data } = useQuery({ queryKey: ['oidc'], queryFn: () => api.get<OIDCSettings>('/settings/oidc') })
  const [draft, setDraft] = useState<Draft | null>(null)
  const [probe, setProbe] = useState<{ ok: boolean; error?: string } | null>(null)
  const [busy, setBusy] = useState(false)
  if (!data) return null

  const edit = () => {
    setProbe(null)
    setDraft({ ...data, public_url: data.public_url || window.location.origin, client_secret: '', clear_secret: false })
  }
  const set = (p: Partial<Draft>) => setDraft((d) => (d ? { ...d, ...p } : d))
  const test = async () => {
    if (!draft) return
    try {
      setProbe(await api.post<{ ok: boolean; error?: string }>('/settings/oidc/test', { issuer: draft.issuer }))
    } catch (e) {
      notifyError(e)
    }
  }
  const save = async () => {
    if (!draft) return
    setBusy(true)
    try {
      const { client_secret, clear_secret, has_secret: _h, callback_url: _c, ...rest } = draft
      const body: Record<string, unknown> = { ...rest }
      if (clear_secret) body.client_secret = ''
      else if (client_secret) body.client_secret = client_secret
      await api.put('/settings/oidc', body)
      setDraft(null)
      notifyOK(t.saved)
      qc.invalidateQueries({ queryKey: ['oidc'] })
      refresh()
    } catch (e) {
      notifyError(e)
    } finally {
      setBusy(false)
    }
  }
  const callback = draft ? `${draft.public_url.replace(/\/+$/, '')}/api/auth/oidc/callback` : ''

  return (
    <section className="cm-panel">
      <Group justify="space-between" align="flex-start">
        <div>
          <h2 className="cm-panel-title">{t.title}</h2>
          {data.enabled ? (
            <Text size="sm">
              {t.enabledWith}<Code>{data.issuer}</Code>{t.admins}{data.admin_groups.join(', ') || t.noGroup}{t.users}{' '}
              {data.user_groups.join(', ') || t.noGroup}
              {data.default_role === 'user' ? t.restUser : t.restNone}
            </Text>
          ) : (
            <Text size="sm" c="dimmed">
              {t.disabled}
            </Text>
          )}
          <Text size="xs" c="dimmed" mt={4}>
            {t.localStill}
          </Text>
        </div>
        <Button variant="default" onClick={edit}>
          {t.configure}
        </Button>
      </Group>

      <Modal opened={draft !== null} onClose={() => setDraft(null)} title={t.title} size="lg">
        {draft && (
          <Stack>
            <Switch label={t.enabled} checked={draft.enabled} onChange={(e) => set({ enabled: e.currentTarget.checked })} />
            <Group align="flex-end" wrap="nowrap">
              <TextInput
                style={{ flex: 1 }}
                label={t.issuer}
                placeholder="https://login.example.com"
                value={draft.issuer}
                onChange={(e) => {
                  set({ issuer: e.currentTarget.value })
                  setProbe(null)
                }}
              />
              <Button variant="default" onClick={test} disabled={!draft.issuer}>
                {t.test}
              </Button>
            </Group>
            {probe && (
              <Alert color={probe.ok ? 'green' : 'red'} p="xs">
                {probe.ok ? t.issuerOK : probe.error}
              </Alert>
            )}
            <TextInput label="Client ID" value={draft.client_id} onChange={(e) => set({ client_id: e.currentTarget.value })} />
            <PasswordInput
              label="Client secret"
              description={draft.has_secret ? t.secretKept : t.secretPublic}
              value={draft.client_secret}
              disabled={draft.clear_secret}
              onChange={(e) => set({ client_secret: e.currentTarget.value })}
              autoComplete="new-password"
            />
            {draft.has_secret && (
              <Switch size="xs" label={t.clearSecret} checked={draft.clear_secret} onChange={(e) => set({ clear_secret: e.currentTarget.checked })} />
            )}
            <TextInput
              label={t.publicURL}
              description={
                <>
                  {t.redirect}<Code>{callback}</Code>
                </>
              }
              value={draft.public_url}
              onChange={(e) => set({ public_url: e.currentTarget.value })}
            />
            <TagsInput label="Scopes" description={t.openidAlways} value={draft.scopes} onChange={(v) => set({ scopes: v })} />
            <TextInput label={t.groupsClaim} value={draft.groups_claim} onChange={(e) => set({ groups_claim: e.currentTarget.value })} />
            <TagsInput label={t.adminGroups} value={draft.admin_groups} onChange={(v) => set({ admin_groups: v })} />
            <TagsInput label={t.userGroups} value={draft.user_groups} onChange={(v) => set({ user_groups: v })} />
            <Select
              label={t.others}
              data={[
                { value: 'none', label: t.noEntry },
                { value: 'user', label: t.asUser },
              ]}
              value={draft.default_role || 'none'}
              onChange={(v) => set({ default_role: v === 'user' ? 'user' : '' })}
              allowDeselect={false}
            />
            <TextInput label={t.buttonText} placeholder={t.buttonPlaceholder} value={draft.button_label} onChange={(e) => set({ button_label: e.currentTarget.value })} />
            <Text size="xs" c="dimmed">
              {t.roleNote}
            </Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={() => setDraft(null)}>
                {t.cancel}
              </Button>
              <Button onClick={save} loading={busy}>
                {t.save}
              </Button>
            </Group>
          </Stack>
        )}
      </Modal>
    </section>
  )
}
