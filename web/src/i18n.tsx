import { createContext, useContext, useState, type ReactNode } from 'react'

export type Lang = 'en' | 'es'

const storageKey = 'cloudminati.lang'

function stored(): Lang {
  try {
    return localStorage.getItem(storageKey) === 'es' ? 'es' : 'en'
  } catch {
    return 'en'
  }
}

let current: Lang = stored()
document.documentElement.lang = current

export const lang = () => current
export const locale = () => (current === 'es' ? 'es-ES' : 'en-GB')

// messages pairs the English texts with their Spanish translation; the type makes both carry the same keys.
export function messages<T>(en: T, es: NoInfer<T>): () => T {
  return () => (current === 'es' ? es : en)
}

export const plural = (n: number, one: string, other: string) => (n === 1 ? one : other)

export const num = (n: number, opts?: Intl.NumberFormatOptions) => n.toLocaleString(locale(), opts)

const LangContext = createContext<{ lang: Lang; setLang: (l: Lang) => void }>({ lang: current, setLang: () => {} })

// Changing the language remounts the children, so module-level message getters read the new one.
export function LangProvider({ children }: { children: ReactNode }) {
  const [value, setValue] = useState<Lang>(current)
  const setLang = (l: Lang) => {
    current = l
    document.documentElement.lang = l
    try {
      localStorage.setItem(storageKey, l)
    } catch {
      // Private mode: the choice lasts until the page reloads.
    }
    setValue(l)
  }
  return (
    <LangContext.Provider value={{ lang: value, setLang }}>
      <div key={value} style={{ display: 'contents' }}>{children}</div>
    </LangContext.Provider>
  )
}

export const useLang = () => useContext(LangContext)
