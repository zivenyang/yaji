// 雅集 P4 GA 浏览器验收（Chrome CDP，无需 Playwright）。
// 由 scripts/ga-browser.sh 调用：Chrome 158 headless + Node 24 内置 WebSocket。
// 覆盖 1440/390/320 × light/dark × zh/en 的发现/详情矩阵，以及登录后
// Studio/统计/治理/Issue/预览关键页；截图 + DOM/console/CSP/溢出断言。
// 输出 BCHECK|PASS|id|desc|detail 行；任何 FAIL 退出码非零。
import { spawn } from 'node:child_process'
import { mkdtemp, mkdir, writeFile, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'

const BASE = (process.env.GA_BASE_URL || '').replace(/\/$/, '')
const PREVIEW = (process.env.GA_PREVIEW_BASE_URL || '').replace(/\/$/, '')
const PASSWORD = process.env.GA_DEV_PASSWORD || ''
const INSTANCE = process.env.GA_INSTANCE_ID || ''
const OUT = process.env.BROWSER_OUT || ''
const CHROME = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const SHOT_DIR = path.join(OUT, 'artifacts', 'browser-screenshots')

if (!BASE || !PASSWORD || !OUT) {
  console.error('缺 GA_BASE_URL/GA_DEV_PASSWORD/BROWSER_OUT')
  process.exit(2)
}
await mkdir(SHOT_DIR, { recursive: true })

let PASS = 0
let FAIL = 0
const failures = []
function check(id, desc, ok, detail = '') {
  if (ok) {
    PASS++
    console.log(`BCHECK|PASS|${id}|${desc}`)
  } else {
    FAIL++
    failures.push(id)
    console.log(`BCHECK|FAIL|${id}|${desc}|${detail}`)
  }
}

// ---------------- 简易 HTTP（Node fetch，带 Cookie） ----------------
const jar = new Map()
async function http(method, url, body, extraHeaders = {}) {
  const headers = { ...extraHeaders }
  if (jar.size) headers.Cookie = [...jar.entries()].map(([k, v]) => `${k}=${v}`).join('; ')
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const res = await fetch(url.startsWith('/') ? BASE + url : url, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body), redirect: 'manual',
  })
  for (const sc of res.headers.getSetCookie?.() || []) {
    const [kv] = sc.split(';')
    const i = kv.indexOf('=')
    if (i > 0) jar.set(kv.slice(0, i), kv.slice(i + 1))
  }
  const text = await res.text()
  let json = null
  try { json = JSON.parse(text) } catch {}
  return { status: res.status, headers: res.headers, text, json }
}
async function login(user) {
  jar.clear()
  let r = await http('POST', '/api/auth/login', { username: user, password: PASSWORD })
  if (r.status !== 200) throw new Error(`login ${user}=${r.status}`)
  r = await http('GET', '/api/auth/session')
  return { csrf: r.json?.csrfToken || '', cookies: new Map(jar) }
}

// ---------------- 准备数据 ----------------
const owner = await login('linjian')
const admin = await login('admin')
let seed = null
let seedDetail = {}
{
  const r = await http('GET', '/api/works?limit=50')
  const items = (r.json?.items || []).filter((w) => w.visibility === 'public' && w.packageName)
  for (const w of items.slice(0, 12)) {
    const d = (await http('GET', `/api/works/${w.id}`)).json || {}
    const v = d.version || {}
    const ww = d.work || {}
    if (v.status === 'published' && v.preview?.entryPath && ww.allowDownload !== false) {
      seed = w
      seedDetail = d
      break
    }
    if (!seed) { seed = w; seedDetail = d }
  }
}
if (!seed) { console.error('找不到 seed 公开作品'); process.exit(2) }
const seedVersion = seedDetail.version || {}
const seedTitle = seedDetail.work?.title || seed.title || ''
const seedIssues = await http('GET', `/api/works/${seed.id}/issues?limit=5`)
// 用管理员登录态确认 admin overview 可用。
jar.clear()
for (const [k, v] of admin.cookies) jar.set(k, v)
const adminOverview = await http('GET', '/api/admin/overview')
check('BROWSER-ADMIN-API', '管理员会话可读 /api/admin/overview（200）', adminOverview.status === 200, `status=${adminOverview.status}`)

// ---------------- Chrome 启动 ----------------
const profile = await mkdtemp(path.join(tmpdir(), 'yaji-ga-chrome-'))
const chrome = spawn(CHROME, [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--hide-scrollbars', '--mute-audio', '--no-sandbox',
  '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank',
], { stdio: ['ignore', 'ignore', 'pipe'] })
let chromeErr = ''
chrome.stderr.on('data', (d) => { chromeErr += d.toString() })

async function waitPort() {
  const file = path.join(profile, 'DevToolsActivePort')
  for (let i = 0; i < 100; i++) {
    try {
      const txt = (await readFile(file, 'utf8')).trim().split('\n')
      const port = Number(txt[0])
      if (port) return port
    } catch {}
    await new Promise((r) => setTimeout(r, 100))
  }
  throw new Error('Chrome DevToolsActivePort 未出现：' + chromeErr.slice(0, 500))
}
const drPort = await waitPort()
let target = null
for (let i = 0; i < 50 && !target; i++) {
  const r = await fetch(`http://127.0.0.1:${drPort}/json/new?about:blank`, { method: 'PUT' })
  if (r.ok) target = await r.json()
  else await new Promise((r2) => setTimeout(r2, 100))
}
if (!target) throw new Error('无法创建 Chrome 页面 target')

// ---------------- CDP 客户端 ----------------
class CDP {
  constructor(ws) {
    this.ws = ws
    this.id = 0
    this.pending = new Map()
    this.listeners = new Map()
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data)
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id)
        this.pending.delete(msg.id)
        if (msg.error) reject(new Error(`${msg.error.message}`))
        else resolve(msg.result)
      } else if (msg.method) {
        for (const fn of this.listeners.get(msg.method) || []) fn(msg.params)
      }
    }
  }
  static async connect(url) {
    const ws = new WebSocket(url)
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = (e) => rej(new Error('WS error')); })
    return new CDP(ws)
  }
  on(method, fn) {
    if (!this.listeners.has(method)) this.listeners.set(method, [])
    this.listeners.get(method).push(fn)
  }
  send(method, params = {}, timeout = 30000) {
    const id = ++this.id
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject })
      this.ws.send(JSON.stringify({ id, method, params }))
      setTimeout(() => {
        if (this.pending.delete(id)) reject(new Error(`CDP timeout ${method}`))
      }, timeout)
    })
  }
}
const cdp = await CDP.connect(target.webSocketDebuggerUrl)
await cdp.send('Page.enable')
await cdp.send('Runtime.enable')
await cdp.send('Log.enable')
await cdp.send('Network.enable')
await cdp.send('Security.enable').catch(() => {})

// 每页诊断事件收集
let pageConsoleErrors = []
let pageCspViolations = []
let pageApiErrors = []
let currentLabel = 'init'
cdp.on('Runtime.consoleAPICalled', (p) => {
  if (p.type === 'error') {
    const text = (p.args || []).map((a) => a.value ?? a.description ?? '').join(' ')
    if (!/Download the React DevTools|favicon/i.test(text)) pageConsoleErrors.push(text.slice(0, 300))
  }
})
cdp.on('Runtime.exceptionThrown', (p) => {
  const d = p.exceptionDetails || {}
  pageConsoleErrors.push(`uncaught: ${d.text || ''} ${d.exception?.description || ''}`.slice(0, 300))
})
cdp.on('Log.entryAdded', (p) => {
  const e = p.entry || {}
  const text = e.text || ''
  if (/Content Security Policy|Refused to (load|execute|apply)|CSP/i.test(text) || e.source === 'security') {
    pageCspViolations.push(text.slice(0, 400))
  } else if (e.level === 'error' && !/favicon|net::ERR_ABORTED/i.test(text)) {
    pageConsoleErrors.push(text.slice(0, 300))
  }
})
cdp.on('Network.responseReceived', (p) => {
  const r = p.response || {}
  if (r.url && r.url.includes('/api/') && r.status >= 400) {
    pageApiErrors.push(`${r.status} ${r.url.replace(BASE, '')}`)
  }
})

const LANG = { zh: 'zh-CN', en: 'en-US' }
const VIEWPORTS = [
  { w: 1440, h: 900, name: '1440' },
  { w: 390, h: 844, name: '390' },
  { w: 320, h: 640, name: '320' },
]

async function evalJs(expr) {
  const r = await cdp.send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true })
  return r.result?.value
}
async function setAuthCookies(cookies) {
  await cdp.send('Network.clearBrowserCookies')
  for (const [name, value] of cookies) {
    await cdp.send('Network.setCookie', { name, value, url: BASE, path: '/', httpOnly: true }).catch(() => {})
  }
}
async function setPrefs(lang, theme) {
  await cdp.send('Emulation.setEmulatedMedia', {
    features: [{ name: 'prefers-color-scheme', value: theme }],
  })
  await cdp.send('Page.navigate', { url: BASE + '/' })
  await waitReady(8000)
  await evalJs(`localStorage.setItem('yaji.lang', ${JSON.stringify(LANG[lang])}); localStorage.setItem('yaji.theme', ${JSON.stringify(theme)}); true`)
}
async function waitReady(timeout = 10000, marker = 'document.readyState==="complete" && document.body && document.body.innerText.length > 20') {
  const start = Date.now()
  while (Date.now() - start < timeout) {
    try { if (await evalJs(marker)) return true } catch {}
    await new Promise((r) => setTimeout(r, 200))
  }
  return false
}
async function shot(name) {
  const r = await cdp.send('Page.captureScreenshot', { format: 'png', fromSurface: true })
  const file = path.join(SHOT_DIR, name + '.png')
  await writeFile(file, Buffer.from(r.data, 'base64'))
  return file
}

async function capture({ page, pathname, lang, theme, vp, auth, marker, label }) {
  currentLabel = label || `${page}-${vp.name}-${theme}-${lang}`
  pageConsoleErrors = []
  pageCspViolations = []
  pageApiErrors = []
  await cdp.send('Emulation.setDeviceMetricsOverride', {
    width: vp.w, height: vp.h, deviceScaleFactor: 1, mobile: vp.w <= 430,
  })
  if (auth === 'owner') await setAuthCookies(owner.cookies)
  else if (auth === 'admin') await setAuthCookies(admin.cookies)
  else await cdp.send('Network.clearBrowserCookies')
  await setPrefs(lang, theme)
  await cdp.send('Page.navigate', { url: BASE + pathname })
  const ready = await waitReady(10000, marker || 'document.readyState==="complete" && document.body && document.body.innerText.length > 30')
  const langOk = (await evalJs('document.documentElement.lang')) === LANG[lang]
  const darkOk = (await evalJs('document.documentElement.classList.contains("dark")')) === (theme === 'dark')
  const overflow = await evalJs('({sw: document.documentElement.scrollWidth, iw: window.innerWidth})')
  const pathOk = await evalJs(`location.pathname`)
  const file = await shot(`browser-${page}-${vp.name}-${theme}-${lang}`)
  const overflowOk = overflow.sw <= overflow.iw + 2
  check(`${label || page}-render`, `${currentLabel} 页面渲染`, ready)
  check(`${label || page}-lang`, `${currentLabel} 语言=${LANG[lang]}`, langOk)
  check(`${label || page}-theme`, `${currentLabel} 主题=${theme}`, darkOk)
  check(`${label || page}-overflow`, `${currentLabel} 无横向溢出（sw=${overflow.sw}, iw=${overflow.iw}）`, overflowOk)
  check(`${label || page}-path`, `${currentLabel} 路由保持 ${pathname}`, String(pathOk).startsWith(pathname.split('?')[0]))
  check(`${label || page}-console`, `${currentLabel} 无 console/uncaught 错误`, pageConsoleErrors.length === 0, pageConsoleErrors.slice(0, 3).join(' | '))
  check(`${label || page}-csp`, `${currentLabel} 无 CSP violation`, pageCspViolations.length === 0, pageCspViolations.slice(0, 2).join(' | '))
  check(`${label || page}-api`, `${currentLabel} 页面 API 无 4xx/5xx`, pageApiErrors.length === 0, pageApiErrors.slice(0, 3).join(' | '))
  return file
}

const screenshots = []
// 1) 发现/详情：3 viewport × 2 theme × 2 lang
for (const vp of VIEWPORTS) {
  for (const theme of ['light', 'dark']) {
    for (const lang of ['zh', 'en']) {
      screenshots.push(await capture({
        page: 'discovery', pathname: '/', lang, theme, vp,
        marker: 'document.readyState==="complete" && document.querySelectorAll(\'a[href*="/works/"]\').length > 0',
      }))
      screenshots.push(await capture({
        page: 'detail', pathname: `/works/${seed.id}`, lang, theme, vp,
        marker: 'document.readyState==="complete" && document.body.innerText.length > 100',
      }))
    }
  }
}
// 2) 登录后关键页：2 组合（1440 light zh / 390 dark en）
const authPages = [
  { page: 'studio', pathname: '/studio', auth: 'owner', marker: 'location.pathname==="/studio" && document.body.innerText.length>100' },
  { page: 'analytics', pathname: '/studio/analytics', auth: 'owner', marker: 'location.pathname.includes("/studio/analytics") && document.body.innerText.length>100' },
  { page: 'admin', pathname: '/admin', auth: 'admin', marker: 'location.pathname.startsWith("/admin") && document.body.innerText.length>100' },
  { page: 'moderation', pathname: '/admin/moderation', auth: 'admin', marker: 'location.pathname.includes("/admin/moderation") && document.body.innerText.length>100' },
  { page: 'issues', pathname: `/works/${seed.id}/issues`, auth: 'owner', marker: 'document.body.innerText.length>80' },
  { page: 'preview', pathname: `/preview/${seed.id}`, auth: 'owner', marker: 'location.pathname.startsWith("/preview") && document.body.innerText.length>10' },
]
for (const combo of [{ vp: VIEWPORTS[0], theme: 'light', lang: 'zh' }, { vp: VIEWPORTS[1], theme: 'dark', lang: 'en' }]) {
  for (const p of authPages) {
    screenshots.push(await capture({ ...p, ...combo }))
  }
}

// 3) 独立预览站真实票据：HTTP 200 + CSP sandbox 头（浏览器渲染由 SPA preview 覆盖）。
{
  jar.clear()
  for (const [k, v] of owner.cookies) jar.set(k, v)
  const t = await http('POST', `/api/works/${seed.id}/versions/${seedVersion.id}/preview-ticket`, {}, { 'X-CSRF-Token': owner.csrf })
  const url = t.json?.url
  check('BROWSER-PREVIEW-TICKET-ISSUE', 'owner 可签发预览票据（200）', t.status === 200 && !!url, `status=${t.status}`)
  if (url) {
    const r = await http('GET', url)
    const csp = r.headers.get('content-security-policy') || ''
    check('BROWSER-PREVIEW-TICKET-200', '独立预览站票据可兑换（200）', r.status === 200, `status=${r.status}`)
    check('BROWSER-PREVIEW-CSP', '预览响应 CSP 含 sandbox', /sandbox/i.test(csp), csp.slice(0, 200))
    check('BROWSER-PREVIEW-NOSNIFF', '预览响应带 nosniff', (r.headers.get('x-content-type-options') || '').toLowerCase().includes('nosniff'))
  }
}

// 4) 截图数量/路径断言
check('BROWSER-SCREENSHOT-COUNT', `截图数量 >= 36（实际 ${screenshots.length}）`, screenshots.length >= 36, String(screenshots.length))

console.log(`BROWSER-SUMMARY pass=${PASS} fail=${FAIL} screenshots=${screenshots.length} cspViolations=${failures.filter((f) => f.endsWith('-csp')).length} consoleErrors=${failures.filter((f) => f.endsWith('-console')).length}`)

// 清理
try { await cdp.send('Browser.close') } catch {}
chrome.kill('SIGKILL')
await rm(profile, { recursive: true, force: true }).catch(() => {})
process.exit(FAIL === 0 ? 0 : 1)
