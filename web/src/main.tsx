import '@mantine/core/styles.css'
import '@mantine/notifications/styles.css'
import './theme.css'
import { MantineProvider, createTheme } from '@mantine/core'
import { Notifications } from '@mantine/notifications'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'
import App from './App.tsx'
import { AuthProvider } from './auth.tsx'
import { LangProvider } from './i18n.tsx'

const font = '-apple-system, BlinkMacSystemFont, "Segoe UI Variable Text", "Segoe UI", Roboto, "Helvetica Neue", sans-serif'

const theme = createTheme({
  primaryColor: 'brand',
  primaryShade: { light: 7, dark: 6 },
  colors: {
    brand: ['#eef4ff', '#dbe6fe', '#bfd3fe', '#93b4fd', '#6090fa', '#3b6ff6', '#2563eb', '#1d4ed8', '#1e40af', '#1e3a8a'],
    dark: ['#e8ebef', '#c5cbd3', '#a9b1bd', '#8790a0', '#4a5260', '#262c35', '#1d222a', '#171b21', '#0f1216', '#0b0d10'],
  },
  fontFamily: font,
  headings: { fontFamily: font, fontWeight: '680' },
  defaultRadius: 'md',
  radius: { md: '8px', lg: '12px' },
  components: {
    Paper: { defaultProps: { radius: 'lg' } },
    Card: { defaultProps: { radius: 'lg' } },
    Modal: { defaultProps: { radius: 'lg' } },
    Badge: { defaultProps: { radius: 'xl' }, styles: { root: { textTransform: 'none', fontWeight: 600, letterSpacing: 0 } } },
    Table: { defaultProps: { verticalSpacing: 'xs', highlightOnHover: true } },
  },
})
const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false } } })

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <MantineProvider theme={theme} defaultColorScheme="auto">
      <Notifications position="top-right" />
      <QueryClientProvider client={queryClient}>
        <AuthProvider>
          <LangProvider>
            <BrowserRouter>
              <App />
            </BrowserRouter>
          </LangProvider>
        </AuthProvider>
      </QueryClientProvider>
    </MantineProvider>
  </StrictMode>,
)
