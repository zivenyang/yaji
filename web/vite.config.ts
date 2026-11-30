import { fileURLToPath, URL } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, type Plugin } from 'vite'

// In `pnpm dev` the SPA is served by Vite, so /api is proxied to the Go
// service on the same host (cookies ignore ports). In production the Go
// service serves the built SPA and the API from one origin.

// 静态文本在 Vite dev/preview 中默认只有 `text/plain`，浏览器可能按 latin-1
// 解码中文。生产 nginx 已用 charset 指令；这里让本地预览也返回 UTF-8。
const utf8StaticText: Plugin = {
  name: 'yaji-utf8-static-text',
  configureServer(server) {
    server.middlewares.use((req, res, next) => {
      const path = (req.url ?? '').split('?')[0]
      if (path !== '/llms.txt' && !path.startsWith('/agent-kit/')) { next(); return }
      const setHeader = res.setHeader.bind(res)
      res.setHeader = ((name: string, value: string | number | readonly string[]) => {
        let nextValue = value
        if (name.toLowerCase() === 'content-type') {
          if (path.endsWith('.zip')) nextValue = 'application/zip'
          else if (path.endsWith('.json')) nextValue = 'application/json; charset=utf-8'
          else nextValue = 'text/plain; charset=utf-8'
        }
        return setHeader(name, nextValue)
      }) as typeof res.setHeader
      next()
    })
  },
  configurePreviewServer(server) {
    server.middlewares.use((req, res, next) => {
      const path = (req.url ?? '').split('?')[0]
      if (path !== '/llms.txt' && !path.startsWith('/agent-kit/')) { next(); return }
      const setHeader = res.setHeader.bind(res)
      res.setHeader = ((name: string, value: string | number | readonly string[]) => {
        let nextValue = value
        if (name.toLowerCase() === 'content-type') {
          if (path.endsWith('.zip')) nextValue = 'application/zip'
          else if (path.endsWith('.json')) nextValue = 'application/json; charset=utf-8'
          else nextValue = 'text/plain; charset=utf-8'
        }
        return setHeader(name, nextValue)
      }) as typeof res.setHeader
      next()
    })
  },
}

const apiOrigin = process.env.YAJI_API_ORIGIN ?? 'http://127.0.0.1:8088'
const proxy = { '/api': { target: apiOrigin, changeOrigin: false } }

export default defineConfig({
  plugins: [react(), tailwindcss(), utf8StaticText],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: { proxy },
  preview: { proxy },
})
