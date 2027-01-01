import { AppShell, Burger, Center, Group, Kbd, Loader, Menu, SegmentedControl, Text, TextInput, UnstyledButton, useMantineColorScheme } from '@mantine/core'
import { useDisclosure, useHotkeys, useMediaQuery } from '@mantine/hooks'
import {
  IconBuilding, IconCpu, IconCloud, IconHome, IconInbox, IconKey, IconLogout, IconPlugConnected, IconRobot, IconSearch, IconSelector, IconTag, IconTrash, IconUsers,
  IconCertificate,
} from '@tabler/icons-react'
import { useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link, Navigate, Route, Routes, useLocation, useNavigate, useParams } from 'react-router'
import { useAuth } from './auth'
import { APITokensModal } from './components/APITokens'
import { ChangePasswordModal } from './components/ChangePassword'
import { LangSwitch } from './components/LangSwitch'
import { Logo } from './components/Logo'
import { messages } from './i18n'
import { AccountPage } from './pages/Account'
import { AccountsPage } from './pages/Accounts'
import { ClientPage } from './pages/Client'
import { ClientsPage } from './pages/Clients'
import { ConnectionsPage } from './pages/Connections'
import { HomePage } from './pages/Home'
import { LoginPage } from './pages/Login'
import { PendingPage } from './pages/Pending'
import { ProjectPage } from './pages/Project'
import { ResourcePage } from './pages/Resource'
import { SearchPage } from './pages/Search'
import { SetupPage } from './pages/Setup'
import { AttributesPage } from './pages/Attributes'
import { RetentionPage } from './pages/Retention'
import { AgentsPage } from './pages/Agents'
import { CertificatePage } from './pages/Certificate'
import { CertificatesPage } from './pages/Certificates'
import { UsersPage } from './pages/Users'

const L = messages(
  {
    searchPlaceholder: 'Search IP, FQDN…',
    searchLabel: 'Search the inventory',
    home: 'Home',
    search: 'Search',
    clients: 'Clients',
    accounts: 'Accounts',
    certificates: 'Certificates',
    pending: 'Unassigned accounts',
    connections: 'Connections',
    agents: 'Agents',
    users: 'Users',
    attributes: 'Attributes',
    retention: 'Retention',
    mainNav: 'Main',
    admin: 'Administrator',
    user: 'User',
    theme: 'Theme',
    auto: 'Automatic',
    light: 'Light',
    dark: 'Dark',
    language: 'Language',
    changePassword: 'Change password',
    mcp: 'AI agents (MCP)',
    signOut: 'Sign out',
    menu: 'Menu',
  },
  {
    searchPlaceholder: 'Buscar IP, FQDN…',
    searchLabel: 'Buscar en el inventario',
    home: 'Inicio',
    search: 'Búsqueda',
    clients: 'Clientes',
    accounts: 'Cuentas',
    certificates: 'Certificados',
    pending: 'Cuentas por asignar',
    connections: 'Conexiones',
    agents: 'Agentes',
    users: 'Usuarios',
    attributes: 'Atributos',
    retention: 'Retención',
    mainNav: 'Principal',
    admin: 'Administrador',
    user: 'Usuario',
    theme: 'Tema',
    auto: 'Automático',
    light: 'Claro',
    dark: 'Oscuro',
    language: 'Idioma',
    changePassword: 'Cambiar contraseña',
    mcp: 'Agentes de IA (MCP)',
    signOut: 'Cerrar sesión',
    menu: 'Menú',
  },
)

function QuickSearch({ onNavigate }: { onNavigate: () => void }) {
  const navigate = useNavigate()
  const ref = useRef<HTMLInputElement>(null)
  const t = L()
  const [q, setQ] = useState('')
  useHotkeys([['/', () => ref.current?.focus()]])
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!q.trim()) return
    navigate(`/search?q=${encodeURIComponent(q.trim())}`)
    setQ('')
    ref.current?.blur()
    onNavigate()
  }
  return (
    <form onSubmit={submit} role="search">
      <TextInput
        ref={ref}
        value={q}
        onChange={(e) => setQ(e.currentTarget.value)}
        placeholder={t.searchPlaceholder}
        aria-label={t.searchLabel}
        leftSection={<IconSearch size={15} />}
        rightSection={<Kbd size="xs">/</Kbd>}
        mb="md"
      />
    </form>
  )
}

function Nav({ onNavigate }: { onNavigate: () => void }) {
  const { user } = useAuth()
  const loc = useLocation()
  const t = L()
  const items = [
    { to: '/', label: t.home, icon: IconHome },
    { to: '/search', label: t.search, icon: IconSearch },
    { to: '/clients', label: t.clients, icon: IconBuilding },
    { to: '/accounts', label: t.accounts, icon: IconCloud },
    { to: '/certificates', label: t.certificates, icon: IconCertificate },
    { to: '/pending', label: t.pending, icon: IconInbox },
  ]
  if (user?.role === 'admin') {
    items.push({ to: '/connections', label: t.connections, icon: IconPlugConnected })
    items.push({ to: '/agents', label: t.agents, icon: IconCpu })
    items.push({ to: '/users', label: t.users, icon: IconUsers })
    items.push({ to: '/attributes', label: t.attributes, icon: IconTag })
    items.push({ to: '/retention', label: t.retention, icon: IconTrash })
  }
  const on = (to: string) => (to === '/' ? loc.pathname === '/' : loc.pathname.startsWith(to))
  return (
    <nav className="cm-nav" aria-label={t.mainNav} style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
      {items.map((it) => (
        <Link key={it.to} to={it.to} className={on(it.to) ? 'is-on' : undefined} aria-current={on(it.to) ? 'page' : undefined} onClick={onNavigate}>
          <it.icon size={17} stroke={1.8} />
          {it.label}
        </Link>
      ))}
    </nav>
  )
}

function UserMenu({ onPassword, onTokens }: { onPassword: () => void; onTokens: () => void }) {
  const { user, logout } = useAuth()
  const { colorScheme, setColorScheme } = useMantineColorScheme()
  const t = L()
  if (!user) return null
  const name = user.display_name || user.email
  const initials = name.split(/[\s@.]+/).filter(Boolean).slice(0, 2).map((s) => s[0]!.toUpperCase()).join('')
  return (
    <Menu position="top-start" width={240} closeOnItemClick={false}>
      <Menu.Target>
        <UnstyledButton style={{ display: 'flex', gap: 10, alignItems: 'center', padding: 8, borderRadius: 8, width: '100%' }}>
          <span style={{ width: 30, height: 30, borderRadius: '50%', background: 'var(--cm-action)', color: '#fff', display: 'grid', placeItems: 'center', fontWeight: 700, fontSize: 12, flex: 'none' }}>
            {initials}
          </span>
          <span style={{ minWidth: 0, flex: 1, lineHeight: 1.3 }}>
            <Text size="sm" fw={550} truncate>{name}</Text>
            <Text size="xs" c="dimmed">{user.role === 'admin' ? t.admin : t.user}</Text>
          </span>
          <IconSelector size={15} color="var(--cm-ink-3)" />
        </UnstyledButton>
      </Menu.Target>
      <Menu.Dropdown>
        <Menu.Label>{t.theme}</Menu.Label>
        <SegmentedControl
          fullWidth
          size="xs"
          mx={4}
          mb={6}
          value={colorScheme}
          onChange={(v) => setColorScheme(v as 'auto' | 'light' | 'dark')}
          data={[
            { value: 'auto', label: t.auto },
            { value: 'light', label: t.light },
            { value: 'dark', label: t.dark },
          ]}
        />
        <Menu.Label>{t.language}</Menu.Label>
        <LangSwitch mx={4} mb={6} />
        <Menu.Divider />
        {user.auth_source === 'local' && (
          <Menu.Item leftSection={<IconKey size={14} />} onClick={onPassword} closeMenuOnClick>
            {t.changePassword}
          </Menu.Item>
        )}
        <Menu.Item leftSection={<IconRobot size={14} />} onClick={onTokens} closeMenuOnClick>
          {t.mcp}
        </Menu.Item>
        <Menu.Item leftSection={<IconLogout size={14} />} onClick={logout}>
          {t.signOut}
        </Menu.Item>
      </Menu.Dropdown>
    </Menu>
  )
}

// The router decodes %2F and %3F in a parameter, so an unchecked one could point an API call elsewhere.
function Detail({ page }: { page: ReactNode }) {
  const { id = '0', key = '0' } = useParams()
  return /^\d+$/.test(id) && /^[\w-]+$/.test(key) ? page : <Navigate to="/" replace />
}

export default function App() {
  const { loading, needsSetup, user } = useAuth()
  const [opened, { toggle, close }] = useDisclosure()
  const [pwOpen, pw] = useDisclosure()
  const [tokensOpen, tokens] = useDisclosure()
  const mobile = useMediaQuery('(max-width: 48em)')

  if (loading) {
    return (
      <Center h="100vh">
        <Loader />
      </Center>
    )
  }
  if (needsSetup) return <SetupPage />
  if (!user) return <LoginPage />

  return (
    <AppShell header={{ height: 56, collapsed: !mobile }} navbar={{ width: 248, breakpoint: 'sm', collapsed: { mobile: !opened } }} padding={0}>
      <AppShell.Header style={{ background: 'var(--cm-panel)', borderColor: 'var(--cm-line)' }}>
        <Group h="100%" px="md" gap="sm">
          <Burger opened={opened} onClick={toggle} size="sm" aria-label={L().menu} />
          <Logo />
        </Group>
      </AppShell.Header>
      <AppShell.Navbar p="md" style={{ background: 'var(--cm-panel)', borderColor: 'var(--cm-line)' }}>
        {!mobile && (
          <div style={{ padding: '4px 6px 18px' }}>
            <Logo />
          </div>
        )}
        <QuickSearch onNavigate={close} />
        <Nav onNavigate={close} />
        <div style={{ marginTop: 'auto' }}>
          <UserMenu onPassword={pw.open} onTokens={tokens.open} />
        </div>
      </AppShell.Navbar>
      <AppShell.Main style={{ background: 'var(--cm-bg)' }}>
        <div className="cm-main">
          <Routes>
            <Route path="/" element={<HomePage />} />
            <Route path="/search" element={<SearchPage />} />
            <Route path="/clients" element={<ClientsPage />} />
            <Route path="/clients/:id" element={<Detail page={<ClientPage />} />} />
            <Route path="/projects/:id" element={<Detail page={<ProjectPage />} />} />
            <Route path="/accounts" element={<AccountsPage />} />
            <Route path="/accounts/:id" element={<Detail page={<AccountPage />} />} />
            <Route path="/resources/:id" element={<Detail page={<ResourcePage />} />} />
            <Route path="/pending" element={<PendingPage />} />
            <Route path="/connections" element={<ConnectionsPage />} />
            <Route path="/users" element={<UsersPage />} />
            <Route path="/retention" element={<RetentionPage />} />
            <Route path="/attributes" element={<AttributesPage />} />
            <Route path="/agents" element={<AgentsPage />} />
            <Route path="/certificates" element={<CertificatesPage />} />
            <Route path="/certificates/:key" element={<Detail page={<CertificatePage />} />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </div>
      </AppShell.Main>
      <ChangePasswordModal opened={pwOpen} onClose={pw.close} />
      <APITokensModal opened={tokensOpen} onClose={tokens.close} />
    </AppShell>
  )
}
