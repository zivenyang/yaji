import { fileURLToPath, URL } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// In `pnpm dev` the SPA is served by Vite, so /api is proxied to the Go
// service on the same host (cookies ignore ports). In production the Go
// service serves the built SPA and the API from one origin.
const apiOrigin = process.env.YAJI_API_ORIGIN ?? 'http://127.0.0.1:8088'
const proxy = { '/api': { target: apiOrigin, changeOrigin: false } }

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: { proxy },
  preview: { proxy },
})
