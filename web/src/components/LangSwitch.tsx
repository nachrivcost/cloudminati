import { SegmentedControl } from '@mantine/core'
import { useLang, type Lang } from '../i18n'

// Language names stay in their own language, so anyone can find theirs.
export function LangSwitch({ mx, mb }: { mx?: number; mb?: number }) {
  const { lang, setLang } = useLang()
  return (
    <SegmentedControl
      fullWidth
      size="xs"
      mx={mx}
      mb={mb}
      value={lang}
      onChange={(v) => setLang(v as Lang)}
      data={[
        { value: 'en', label: 'English' },
        { value: 'es', label: 'Español' },
      ]}
    />
  )
}
