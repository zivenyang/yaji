import { mkdir, writeFile } from 'node:fs/promises'

const BASE = process.env.BASE ?? 'http://127.0.0.1:8787'
const OUT = process.env.OUT ?? '/tmp/yaji-walkthrough/shots'
const MODE = process.env.MODE ?? 'auto'
const CDP = process.env.CDP ?? 'http://127.0.0.1:9222'

await mkdir(OUT, { recursive: true })

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
const targets = await (await fetch(`${CDP}/json/list`)).json()
const target = targets.find(item => item.type === 'page')
if (!target) throw new Error('no Chrome page target; start Chrome with remote debugging')
const ws = new WebSocket(target.webSocketDebuggerUrl)
await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject })

let messageId = 0
const pending = new Map()
const listeners = new Map()
const errors = []
ws.onmessage = event => {
  const message = JSON.parse(event.data)
  if (message.id) {
    const handler = pending.get(message.id)
    if (handler) { pending.delete(message.id); handler(message) }
    return
  }
  if (message.method === 'Runtime.exceptionThrown') {
    errors.push(`[exception] ${message.params.exceptionDetails?.text ?? 'unknown'} ${message.params.exceptionDetails?.exception?.description ?? ''}`)
  }
  if (message.method === 'Log.entryAdded' && message.params.entry.level === 'error') {
    errors.push(`[log] ${message.params.entry.text}`)
  }
  for (const listener of listeners.get(message.method) ?? []) listener(message.params)
}

function send(method, params = {}) {
  return new Promise((resolve, reject) => {
    const id = ++messageId
    pending.set(id, message => message.error ? reject(new Error(`${method}: ${message.error.message}`)) : resolve(message.result))
    ws.send(JSON.stringify({ id, method, params }))
  })
}
function once(method, timeout = 12000) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`timeout ${method}`)), timeout)
    const handler = params => { clearTimeout(timer); listeners.set(method, (listeners.get(method) ?? []).filter(item => item !== handler)); resolve(params) }
    listeners.set(method, [...(listeners.get(method) ?? []), handler])
  })
}
async function evaluate(expression) {
  const result = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
  if (result.exceptionDetails) throw new Error(result.exceptionDetails.text)
  return result.result.value
}

await send('Page.enable')
await send('Runtime.enable')
await send('Log.enable')

async function setPrefs(theme, lang) {
  await evaluate(`localStorage.setItem('yaji.theme', ${JSON.stringify(theme)}); localStorage.setItem('yaji.lang', ${JSON.stringify(lang)}); true`)
}

async function waitReady() {
  const deadline = Date.now() + 8000
  while (Date.now() < deadline) {
    const ready = await evaluate(`(() => { const root = document.getElementById('root'); return !!root && root.children.length > 0 && document.body.innerText.length > 40 && !document.body.innerText.includes('正在读取服务端数据') })()`)
    if (ready) return true
    await sleep(150)
  }
  return false
}

async function goto(path, { theme = 'light', lang = 'zh-CN', width = 1440, height = 900 } = {}) {
  await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false })
  await send('Page.navigate', { url: `${BASE}/` })
  await once('Page.loadEventFired').catch(() => {})
  await setPrefs(theme, lang)
  const loaded = once('Page.loadEventFired').catch(() => {})
  await send('Page.navigate', { url: `${BASE}${path}` })
  await loaded
  await waitReady()
  await sleep(500)
}

async function clickByText(text) {
  return evaluate(`(() => { const target = [...document.querySelectorAll('button')].find(node => node.textContent.includes(${JSON.stringify(text)})); if (!target) return false; target.click(); return true })()`)
}

const results = []
async function shoot(name, path, options = {}, action) {
  errors.length = 0
  await goto(path, options)
  if (action) { await action(); await sleep(400) }
  const overflow = await evaluate(`({ scrollWidth: document.documentElement.scrollWidth, innerWidth: window.innerWidth, scrollHeight: document.documentElement.scrollHeight, innerHeight: window.innerHeight })`)
  const { data } = await send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false })
  await writeFile(`${OUT}/${name}.png`, Buffer.from(data, 'base64'))
  const row = {
    name, path,
    viewport: `${options.width ?? 1440}x${options.height ?? 900}`,
    theme: options.theme ?? 'light',
    lang: options.lang ?? 'zh-CN',
    overflowX: overflow.scrollWidth - overflow.innerWidth,
    overflowY: Math.max(0, overflow.scrollHeight - overflow.innerHeight),
    errors: [...new Set(errors)],
  }
  results.push(row)
  console.log(JSON.stringify(row))
}

const autoShots = [
  ['01-discover-1440-light-zh', '/', {}],
  ['02-archived-detail-1440-light-zh', '/works/wk_archived', {}],
  ['03-prerelease-only-1440-light-zh', '/works/wk_prerelease', {}],
  ['04-prerelease-selected-1440-light-zh', '/works/wk_skill_rc?version=ver_krc11', {}],
  ['05-prerelease-confirm-1440-light-zh', '/works/wk_skill_rc?version=ver_krc11', {}, async () => { await clickByText('安装预发布版本') }],
  ['06-no-version-1440-light-zh', '/works/wk_none', {}],
  ['07-collection-1440-light-zh', '/works/wk_collection', {}],
  ['08-bundle-1440-light-zh', '/works/wk_bundle', {}],
  ['09-license-conflict-1440-light-zh', '/works/wk_conflict', {}],
  ['10-takedown-410-1440-light-zh', '/works/wk_takedown_public', {}],
  ['11-owner-appeal-1440-light-zh', '/works/wk_owner', {}],
  ['12-studio-1440-light-zh', '/studio/works/wk_studio', {}],
  ['13-admin-overview-auto-1440-light-zh', '/admin', {}],
  ['14-admin-quarantine-1440-light-zh', '/admin/moderation?tab=quarantine', {}],
  ['15-admin-appeals-1440-light-zh', '/admin/moderation?tab=appeals', {}],
  ['16-admin-content-1440-light-zh', '/admin/content', {}],
  ['17-discover-390-light-zh', '/', { width: 390, height: 844 }],
  ['18-archived-detail-390-light-zh', '/works/wk_archived', { width: 390, height: 844 }],
  ['19-studio-390-light-zh', '/studio/works/wk_studio', { width: 390, height: 844 }],
  ['20-discover-320-light-zh', '/', { width: 320, height: 568 }],
  ['21-collection-320-light-zh', '/works/wk_collection', { width: 320, height: 568 }],
  ['22-discover-1440-dark-zh', '/', { theme: 'dark' }],
  ['23-collection-1440-dark-zh', '/works/wk_collection', { theme: 'dark' }],
  ['24-discover-1440-light-en', '/', { lang: 'en-US' }],
  ['25-bundle-1440-light-en', '/works/wk_bundle', { lang: 'en-US' }],
  ['26-admin-overview-1440-light-en', '/admin', { lang: 'en-US' }],
  ['30-conflict-license-scroll-1440-light-zh', '/works/wk_conflict', {}, async () => { await evaluate('window.scrollTo(0, document.body.scrollHeight)') }],
  ['31-collection-preview-1440-light-zh', '/works/wk_collection', {}, async () => { await evaluate('window.scrollTo(0, 520)') }],
  ['32-studio-legal-scroll-1440-light-zh', '/studio/works/wk_studio', {}, async () => { await evaluate('window.scrollTo(0, 1100)') }],
  ['33-studio-versions-scroll-1440-light-zh', '/studio/works/wk_studio', {}, async () => { await evaluate('window.scrollTo(0, 2100)') }],
]

const manualShots = [
  ['27-admin-overview-manual-1440-light-zh', '/admin', {}],
  ['28-studio-manual-1440-light-zh', '/studio/works/wk_studio', {}],
  ['29-admin-approvals-manual-1440-light-zh', '/admin/approvals', {}],
  ['34-studio-main-manual-1440-light-zh', '/studio', {}],
]

for (const [name, path, options, action] of MODE === 'manual' ? manualShots : autoShots) {
  await shoot(name, path, options, action)
}

await writeFile(`${OUT}/${MODE}-report.json`, JSON.stringify({ base: BASE, generatedAt: new Date().toISOString(), results }, null, 2))
console.log(`done ${MODE}: ${results.length} shots`)
ws.close()
