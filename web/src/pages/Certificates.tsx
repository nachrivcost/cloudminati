import { Button, Checkbox, Group, Modal, NumberInput, SegmentedControl, Stack, TagsInput, Text, TextInput, Title } from '@mantine/core'
import { useDisclosure } from '@mantine/hooks'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'
import { api, type CertList, type CertPolicy, type CertPolicyResponse, type CryptoPolicy, type CryptoPolicyResponse } from '../api'
import { protocolLabel } from '../crypto'
import { useAuth } from '../auth'
import { CertTable } from '../components/CertTable'
import { notifyError, notifyOK } from '../components/errors'
import { messages, num } from '../i18n'

const L = messages(
  {
    policyTitle: 'Certificate policy',
    saved: 'Policy saved',
    policyHint: 'Applied when querying: changing it recalculates nothing and raises no alerts.',
    minRSA: 'Minimum RSA key size',
    weakSigs: 'Weak signatures',
    expiring: 'Expiring',
    days: ' days',
    defaults: 'Defaults',
    save: 'Save',
    title: 'Certificates',
    subtitle: 'From the provider and those the agents find, one row per fingerprint.',
    policy: 'Policy',
    tlsPolicy: 'TLS policy',
    tlsPolicyTitle: 'TLS policy of load balancers and CDNs',
    minTLS: 'Oldest acceptable version',
    minTLSHint: 'A listener that accepts an older version is weak.',
    weakCiphers: 'Weak cipher parts',
    weakCiphersHint: 'A cipher suite whose name contains one of these parts (RC4, 3DES, CBC…) is weak.',
    all: 'All',
    expired: 'Expired',
    expiringSoon: 'Expiring',
    weak: 'Weak',
    placeholder: 'Name, issuer:… alg:rsa-1024 sha256:…',
    filter: 'Filter certificates',
    loading: 'Loading…',
    count: (n: number, total: string) => `${total} ${n === 1 ? 'certificate' : 'certificates'}`,
    more: 'Show more',
  },
  {
    policyTitle: 'Política de certificados',
    saved: 'Política guardada',
    policyHint: 'Se aplica al consultar: cambiarla no recalcula nada y no genera avisos.',
    minRSA: 'Tamaño mínimo de clave RSA',
    weakSigs: 'Firmas débiles',
    expiring: 'Próximo a caducar',
    days: ' días',
    defaults: 'Valores por defecto',
    save: 'Guardar',
    title: 'Certificados',
    subtitle: 'Del proveedor y los que encuentran los agentes, una fila por huella.',
    policy: 'Política',
    tlsPolicy: 'Política TLS',
    tlsPolicyTitle: 'Política TLS de balanceadores y CDN',
    minTLS: 'Versión más antigua aceptable',
    minTLSHint: 'Un listener que acepta una versión anterior es débil.',
    weakCiphers: 'Partes de cifrado débiles',
    weakCiphersHint: 'Una suite cuyo nombre contiene una de estas partes (RC4, 3DES, CBC…) es débil.',
    all: 'Todos',
    expired: 'Caducados',
    expiringSoon: 'Caducan pronto',
    weak: 'Débiles',
    placeholder: 'Nombre, emisor:… alg:rsa-1024 sha256:…',
    filter: 'Filtrar certificados',
    loading: 'Cargando…',
    count: (n, total) => `${total} ${n === 1 ? 'certificado' : 'certificados'}`,
    more: 'Ver más',
  },
)

const PAGE = 100

function PolicyModal({ opened, onClose }: { opened: boolean; onClose: () => void }) {
  const t = L()
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['cert-policy'], queryFn: () => api.get<CertPolicyResponse>('/certificate-policy'), enabled: opened })
  const [p, setP] = useState<CertPolicy | null>(null)
  useEffect(() => {
    if (data) setP(data.policy)
  }, [data])
  if (!data || !p) return <Modal opened={opened} onClose={onClose} title={t.policyTitle} />
  const save = async () => {
    try {
      await api.put('/certificate-policy', p)
      notifyOK(t.saved)
      await qc.invalidateQueries()
      onClose()
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Modal opened={opened} onClose={onClose} title={t.policyTitle}>
      <Stack>
        <Text size="sm" c="dimmed">{t.policyHint}</Text>
        <NumberInput label={t.minRSA} suffix=" bits" min={0} max={16384} step={1024} value={p.min_rsa_bits}
          onChange={(v) => setP({ ...p, min_rsa_bits: Number(v) || 0 })} />
        <Checkbox.Group label={t.weakSigs} value={p.weak_hashes} onChange={(v) => setP({ ...p, weak_hashes: v })}>
          <Group mt={6}>
            {data.known_hashes.map((h) => <Checkbox key={h} value={h} label={h} />)}
          </Group>
        </Checkbox.Group>
        <NumberInput label={t.expiring} suffix={t.days} min={1} max={365} value={p.expiring_days}
          onChange={(v) => setP({ ...p, expiring_days: Number(v) || 1 })} />
        <Group justify="space-between">
          <Button variant="subtle" onClick={() => setP(data.default)}>{t.defaults}</Button>
          <Button onClick={save}>{t.save}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}

function TLSPolicyModal({ opened, onClose }: { opened: boolean; onClose: () => void }) {
  const t = L()
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: ['crypto-policy'], queryFn: () => api.get<CryptoPolicyResponse>('/crypto-policy'), enabled: opened })
  const [p, setP] = useState<CryptoPolicy | null>(null)
  useEffect(() => {
    if (data) setP(data.policy)
  }, [data])
  if (!data || !p) return <Modal opened={opened} onClose={onClose} title={t.tlsPolicyTitle} />
  const save = async () => {
    try {
      await api.put('/crypto-policy', p)
      notifyOK(t.saved)
      await qc.invalidateQueries()
      onClose()
    } catch (e) {
      notifyError(e)
    }
  }
  return (
    <Modal opened={opened} onClose={onClose} title={t.tlsPolicyTitle}>
      <Stack>
        <Text size="sm" c="dimmed">{t.policyHint}</Text>
        <div>
          <Text size="sm" fw={500}>{t.minTLS}</Text>
          <Text size="xs" c="dimmed" mb={6}>{t.minTLSHint}</Text>
          <SegmentedControl size="xs" value={p.min_tls} onChange={(v) => setP({ ...p, min_tls: v })}
            data={data.protocols.map((v) => ({ value: v, label: protocolLabel(v) }))} />
        </div>
        <TagsInput label={t.weakCiphers} description={t.weakCiphersHint} value={p.weak_ciphers}
          onChange={(v) => setP({ ...p, weak_ciphers: v.map((s) => s.trim().toUpperCase()).filter(Boolean) })} />
        <Group justify="space-between">
          <Button variant="subtle" onClick={() => setP(data.default)}>{t.defaults}</Button>
          <Button onClick={save}>{t.save}</Button>
        </Group>
      </Stack>
    </Modal>
  )
}

// CertificatesPage lists every certificate once with its locations; the overview's figures open it filtered.
export function CertificatesPage() {
  const t = L()
  const { user } = useAuth()
  const [params, setParams] = useSearchParams()
  const [policy, { open, close }] = useDisclosure()
  const [tlsPolicy, tlsModal] = useDisclosure()
  const [text, setText] = useState(params.get('q') ?? '')
  const [pages, setPages] = useState(1)
  const status = params.get('status') ?? ''
  const query = new URLSearchParams(params)
  query.set('limit', String(PAGE * pages))
  const { data, isLoading, error } = useQuery({
    queryKey: ['certificates', query.toString()],
    queryFn: () => api.get<CertList>(`/certificates?${query}`),
  })
  const set = (key: string, value: string) => {
    const next = new URLSearchParams(params)
    if (value) next.set(key, value)
    else next.delete(key)
    setPages(1)
    setParams(next)
  }
  const c = data?.counts
  const label = (name: string, n?: number) => (n === undefined ? name : `${name} (${num(n)})`)
  return (
    <Stack>
      <Group justify="space-between" align="flex-end">
        <div>
          <Title order={2}>{t.title}</Title>
          <Text c="dimmed" size="sm">{t.subtitle}</Text>
        </div>
        {user?.role === 'admin' && (
          <Group gap="xs">
            <Button variant="default" size="xs" onClick={tlsModal.open}>{t.tlsPolicy}</Button>
            <Button variant="default" size="xs" onClick={open}>{t.policy}</Button>
          </Group>
        )}
      </Group>
      <PolicyModal opened={policy} onClose={close} />
      <TLSPolicyModal opened={tlsPolicy} onClose={tlsModal.close} />
      <Group justify="space-between">
        <SegmentedControl
          size="xs"
          value={status}
          onChange={(v) => set('status', v)}
          data={[
            { value: '', label: label(t.all, c?.total) },
            { value: 'expired', label: label(t.expired, c?.expired) },
            { value: 'expiring', label: label(t.expiringSoon, c?.expiring) },
            { value: 'weak', label: label(t.weak, c?.weak) },
          ]}
        />
        <form onSubmit={(e) => { e.preventDefault(); set('q', text.trim()) }}>
          <TextInput size="xs" w={320} placeholder={t.placeholder} value={text}
            onChange={(e) => setText(e.currentTarget.value)} aria-label={t.filter} />
        </form>
      </Group>
      {error && <Text c="red" size="sm">{(error as Error).message}</Text>}
      <Text size="sm" c="dimmed">
        {isLoading ? t.loading : t.count(data?.total ?? 0, data ? num(data.total) : '0')}
      </Text>
      {data && data.entries.length > 0 && <CertTable entries={data.entries} />}
      {data && data.entries.length < data.total && (
        <Button variant="light" onClick={() => setPages(pages + 1)} style={{ alignSelf: 'center' }}>{t.more}</Button>
      )}
    </Stack>
  )
}
