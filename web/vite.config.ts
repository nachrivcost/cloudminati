import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// In development the API runs on the Go server.
export default defineConfig({
  plugins: [react()],
  server: { proxy: { '/api': 'http://localhost:8080' } },
  // Embedded by internal/webui with the webui build tag.
  build: { outDir: '../internal/webui/dist', emptyOutDir: true, chunkSizeWarningLimit: 1024 },
})
