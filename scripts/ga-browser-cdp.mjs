// 雅集 P4 GA 浏览器验收（Chrome CDP，无需 Playwright）。
// 由 scripts/ga-browser.sh 调用：Chrome 158 headless + Node 24 内置 WebSocket。
// 覆盖 1440/390/320 × light/dark × zh/en 的发现/详情矩阵，以及登录后
// Studio/统计/治理/Issue/预览关键页；截图 + DOM/console/CSP/溢出断言。
// 输出 BCHECK|PASS|id|desc|detail 行；任何 FAIL 退出码非零。
import { spawn } from 'node:child_process'
import { mkdtemp, mkdir, lstat, writeFile, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'

const BASE = (process.env.GA_BASE_URL || '').replace(/\/$/, '')
const PREVIEW = (process.env.GA_PREVIEW_BASE_URL || '').replace(/\/$/, '')
const INSTANCE = process.env.GA_INSTANCE_ID || ''
const OUT = process.env.BROWSER_OUT || ''
const CHROME = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const SHOT_DIR = path.join(OUT, 'artifacts', 'browser-screenshots')

if (!BASE.startsWith('https://') || !INSTANCE || !OUT) {
  console.error('缺 HTTPS GA_BASE_URL/GA_INSTANCE_ID/BROWSER_OUT')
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
  if (jar.size && new URL(url,BASE).origin===BASE) headers.Cookie = [...jar.entries()].map(([k, v]) => `${k}=${v}`).join('; ')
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
  const file = process.env['YAJI_SMOKE_'+user.toUpperCase()+'_SESSION_FILE']
  const stat = await lstat(file)
  if (!stat.isFile() || stat.uid!==process.getuid() || (stat.mode & 0o077)) throw new Error('需要仅本人可读的测试会话文件')
  for (const line of (await readFile(file,'utf8')).split(/\r?\n/)) {
    const [host,subdomains,path,secure,expiry,name,value] = line.replace(/^#HttpOnly_/,'').split('\t')
    if (host!==new URL(BASE).hostname || subdomains!=='FALSE' || path!=='/' || secure!=='TRUE') continue
    if (expiry!=='0' && !(Number(expiry)*1000>Date.now())) continue
    if (['yaji_session','yaji_csrf'].includes(name) && value) jar.set(name,value)
  }
  const r = await http('GET', '/api/auth/session')
  if (r.json?.instance?.id !== INSTANCE || !r.json.user || (user==='admin')!==(r.json.user.role==='admin')) throw new Error('请核对平台测试会话和实例')
  return { username:r.json.user.username, csrf: r.json?.csrfToken || '', cookies: new Map(jar) }
}
function asUser(cookies) {
  jar.clear()
  for (const [k, v] of cookies) jar.set(k, v)
}

// ---------------- 准备数据 ----------------
const owner = await login('owner')
const admin = await login('admin')
let seed = null
let seedDetail = {}
{
  // catalog 提供 owner.username；优先选 平台验收成员拥有的 web 预览作品（issue 夹具清理需要 owner）。
  const cat = await http('GET', '/api/registry/catalog?snapshot=1')
  const ownerMap = new Map()
  for (const it of (cat.json?.items || [])) ownerMap.set(it.workId, (it.owner || {}).username || '')
  const r = await http('GET', '/api/works?limit=50')
  const items = (r.json?.items || []).filter((w) => w.visibility === 'public' && w.packageName)
  let fallback = null
  for (const w of items.slice(0, 20)) {
    const d = (await http('GET', `/api/works/${w.id}`)).json || {}
    const v = d.version || {}
    const ww = d.work || {}
    if (v.status === 'published' && v.preview?.entryPath && ww.allowDownload !== false) {
      const isOwnedWeb = ownerMap.get(w.id) === owner.username && v.preview?.kind === 'web'
      if (!fallback) fallback = [w, d]
      if (isOwnedWeb) { seed = w; seedDetail = d; break }
    }
  }
  if (!seed && fallback) [seed, seedDetail] = fallback
}
if (!seed) { console.error('找不到 seed 公开作品'); process.exit(2) }
const seedVersion = seedDetail.version || {}
const seedTitle = seedDetail.work?.title || seed.title || ''
const previewEntry = seedVersion.preview?.entryPath || ''
const previewKind = seedVersion.preview?.kind || ''

// 已知 Issue 详情夹具：真实正文 + 评论（用于 detail 页断言，非列表文字）。
let issueNumber = null
let issueBody = ''
let issueComment = ''
let issueID = ''
{
  asUser(owner.cookies)
  const title = `P4 浏览器验收 Issue ${Date.now()}`
  issueBody = `浏览器验收正文标记 BODY-${Date.now()}`
  issueComment = `浏览器验收评论标记 COMMENT-${Date.now()}`
  const created = await http('POST', `/api/works/${seed.id}/issues`,
    { title, body: issueBody }, { 'X-CSRF-Token': owner.csrf })
  const issue = created.json?.issue || created.json || {}
  issueID = issue.id || ''
  issueNumber = issue.number
  if (created.status >= 200 && created.status < 300 && issueID) {
    const cmt = await http('POST', `/api/issues/${issueID}/comments`,
      { body: issueComment }, { 'X-CSRF-Token': owner.csrf })
    check('BROWSER-ISSUE-FIXTURE', '创建带正文/评论的 Issue 详情夹具', cmt.status >= 200 && cmt.status < 300,
      `create=${created.status} comment=${cmt.status}`)
  } else {
    check('BROWSER-ISSUE-FIXTURE', '创建带正文/评论的 Issue 详情夹具', false, `create=${created.status}`)
  }
}

// 管理员会话确认 admin overview 可用。
asUser(admin.cookies)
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
  send(method, params = {}, timeout = 30000, sessionId = undefined) {
    const id = ++this.id
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject })
      const msg = { id, method, params }
      if (sessionId) msg.sessionId = sessionId
      this.ws.send(JSON.stringify(msg))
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
const frameContexts = new Map() // frameId -> contextId
const iframeSessions = [] // OOPIF iframe target sessions
cdp.on('Target.attachedToTarget', (p) => {
  if (p.targetInfo?.type === 'iframe') iframeSessions.push({ sessionId: p.sessionId, url: p.targetInfo.url || '' })
})
await cdp.send('Target.setAutoAttach', { autoAttach: true, waitForDebuggerOnStart: false, flatten: true }).catch(() => {})
const discoveredTargets = []
cdp.on('Target.targetCreated', (p) => { if (p.targetInfo) discoveredTargets.push(p.targetInfo) })
cdp.on('Target.targetInfoChanged', (p) => { if (p.targetInfo) discoveredTargets.push(p.targetInfo) })
await cdp.send('Target.setDiscoverTargets', { discover: true }).catch(() => {})
await cdp.send('Target.getTargets').then((r) => { for (const t of r.targetInfos || []) discoveredTargets.push(t) }).catch(() => {})
cdp.on('Runtime.executionContextCreated', (p) => {
  const c = p.context || {}
  const frameId = c.auxData?.frameId
  if (frameId && c.id) frameContexts.set(frameId, c.id)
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
async function frameUrls() {
  const urls = []
  const walk = (node) => {
    if (!node) return
    if (node.frame?.url) urls.push(node.frame.url)
    for (const child of node.childFrames || []) walk(child)
  }
  try {
    const tree = await cdp.send('Page.getFrameTree')
    walk(tree.frameTree)
  } catch {}
  return urls
}
async function evalInContext(contextId, expr) {
  const r = await cdp.send('Runtime.evaluate', { expression: expr, returnByValue: true, awaitPromise: true, contextId })
  return r.result?.value
}
async function shot(name) {
  const r = await cdp.send('Page.captureScreenshot', { format: 'png', fromSurface: true })
  const file = path.join(SHOT_DIR, name + '.png')
  await writeFile(file, Buffer.from(r.data, 'base64'))
  return file
}

async function capture({ page, pathname, lang, theme, vp, auth, marker, label, extra }) {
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
  if (typeof extra === 'function') await extra(`${label || page}`, vp, theme, lang)
  return file
}

const screenshots = []

// 真实 iframe 预览断言：SPA 必须真的挂载 /pv/ ticket iframe 且 iframe 资源已加载；
// 再用同一浏览器直接渲染 ticket URL 证明内容可渲染（不是空态文字）。
async function previewExtra(label, vp, theme, lang) {
  const iframe = await evalJs(`(() => { const f = document.querySelector('iframe'); return f ? { src: f.getAttribute('src') || f.src, title: f.title || '' } : null })()`)
  check(`${label}-iframe-present`, '预览页存在真实 iframe 元素', !!iframe, JSON.stringify(iframe))
  const src = iframe?.src || ''
  check(`${label}-iframe-src`, 'iframe src 为 /pv/ 预览票据 URL', src.includes('/pv/'), src.slice(0, 160))
  // 多重证据：frame tree / OOPIF target / 局部截图差分。任何一项证明 iframe 真渲染即可。
  let urls = []
  let pvSession = null
  let iframeTarget = null
  for (let i = 0; i < 50; i++) {
    urls = await frameUrls()
    pvSession = iframeSessions.find((x) => (x.url || '').includes('/pv/')) || null
    iframeTarget = discoveredTargets.find((t) => (t.type === 'iframe' && (t.url || '').includes('/pv/'))) || null
    if (urls.some((u) => u.includes('/pv/')) || pvSession || iframeTarget) break
    await new Promise((r) => setTimeout(r, 200))
  }
  if (!pvSession && iframeTarget) {
    try {
      const att = await cdp.send('Target.attachToTarget', { targetId: iframeTarget.targetId, flatten: true })
      if (att?.sessionId) pvSession = { sessionId: att.sessionId, url: iframeTarget.url }
    } catch {}
  }
  // 局部截图差分：隐藏 iframe 前后同一区域截图必须不同，证明 iframe 提供了可见内容。
  let frameDiff = false
  let diffDetail = ''
  try {
    const box = await evalJs(`(() => { const f=document.querySelector('iframe'); if(!f) return null; const r=f.getBoundingClientRect(); return {x:Math.max(0,r.x),y:Math.max(0,r.y),width:Math.max(1,r.width),height:Math.max(1,r.height)} })()`)
    if (box && box.width > 40 && box.height > 40) {
      const clip = { x: Math.round(box.x), y: Math.round(box.y), width: Math.round(box.width), height: Math.round(box.height), scale: 1 }
      const a = await cdp.send('Page.captureScreenshot', { format: 'png', clip })
      await evalJs('(() => { const f=document.querySelector("iframe"); if(f) f.style.visibility="hidden"; return true })()')
      await new Promise((r) => setTimeout(r, 400))
      const b = await cdp.send('Page.captureScreenshot', { format: 'png', clip })
      await evalJs('(() => { const f=document.querySelector("iframe"); if(f) f.style.visibility="visible"; return true })()')
      frameDiff = a.data !== b.data
      diffDetail = `box=${Math.round(box.width)}x${Math.round(box.height)}`
    }
  } catch (e) { diffDetail = String(e).slice(0, 120) }
  const loaded = urls.some((u) => u.includes('/pv/')) || !!pvSession || frameDiff
  check(`${label}-iframe-loaded`, 'iframe 真实加载 /pv/ 预览资源（frame/OOPIF/像素差分）', loaded,
    `frames=${urls.join('|').slice(0, 160)} targets=${discoveredTargets.filter((t) => t.type === 'iframe').map((t) => t.url).join('|').slice(0, 160)} diff=${frameDiff} ${diffDetail}`)
  check(`${label}-iframe-pixels`, 'iframe 区域在隐藏前后截图不同（真实渲染而非空占位）', frameDiff, diffDetail)
  let frameLen = 0
  let contentChecked = false
  if (pvSession) {
    try {
      const r = await cdp.send('Runtime.evaluate', {
        expression: '({htmlLen:(document.documentElement?document.documentElement.innerHTML.length:0), ready:document.readyState})',
        returnByValue: true,
      }, 15000, pvSession.sessionId)
      frameLen = r.result?.value?.htmlLen || 0
      contentChecked = true
      check(`${label}-iframe-content`, 'iframe 内部 DOM 真实渲染（OOPIF session html 长度>20）', frameLen > 20, `len=${frameLen}`)
    } catch (e) {
      check(`${label}-iframe-content`, 'iframe 内部 DOM 真实渲染（OOPIF 读取失败）', false, String(e).slice(0, 160))
      contentChecked = true
    }
  }
  if (!contentChecked) {
    // 无法读 iframe 内部 DOM 时，以“iframe 区域截图差分 + ticket URL 直接渲染”双重证据代替。
    check(`${label}-iframe-content`, 'iframe 内部 DOM 真实渲染（跨 origin 限制：像素差分+直接渲染证据）', frameDiff)
  }
  // 直接渲染 ticket URL：证明真实预览内容可渲染（CSP sandbox / 文件内容非空）。
  if (src) {
    await cdp.send('Page.navigate', { url: src })
    const ok = await waitReady(10000, 'document.readyState==="complete" && document.documentElement && document.documentElement.innerHTML.length>20')
    const rendered = await evalJs('({ready:document.readyState, htmlLen:(document.documentElement?document.documentElement.innerHTML.length:0), textLen:((document.body&&document.body.innerText)||"").length})')
    check(`${label}-real-render`, '浏览器直接渲染预览 ticket 内容非空（真实响应）', ok && rendered.htmlLen > 20, JSON.stringify(rendered))
    screenshots.push(await shot(`browser-preview-frame-${vp.name}-${theme}-${lang}`))
  }
}

async function issueExtra(label) {
  const text = await evalJs('document.body ? document.body.innerText : ""')
  check(`${label}-issue-body`, 'Issue 详情包含已知正文', typeof text === 'string' && text.includes(issueBody) && issueBody.length > 0, `len=${(text || '').length}`)
  check(`${label}-issue-comment`, 'Issue 详情包含已知评论', typeof text === 'string' && text.includes(issueComment) && issueComment.length > 0)
}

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

// 2) 登录后关键页：4 组合（含 320 明暗中英）
const authPages = [
  { page: 'studio', pathname: '/studio', auth: 'owner', marker: 'location.pathname==="/studio" && document.body.innerText.length>100' },
  { page: 'analytics', pathname: '/studio/analytics', auth: 'owner', marker: 'location.pathname.includes("/studio/analytics") && document.body.innerText.length>100' },
  { page: 'admin', pathname: '/admin', auth: 'admin', marker: 'location.pathname.startsWith("/admin") && document.body.innerText.length>100' },
  { page: 'moderation', pathname: '/admin/moderation', auth: 'admin', marker: 'location.pathname.includes("/admin/moderation") && document.body.innerText.length>100' },
  { page: 'issues', pathname: `/works/${seed.id}/issues`, auth: 'owner', marker: 'document.body.innerText.length>80' },
]
if (issueNumber != null) {
  authPages.push({
    page: 'issue-detail', pathname: `/works/${seed.id}/issues/${issueNumber}`, auth: 'owner',
    marker: `document.body.innerText.includes(${JSON.stringify(issueBody)}) && document.body.innerText.includes(${JSON.stringify(issueComment)})`,
    extra: issueExtra,
  })
}
if (previewEntry) {
  authPages.push({
    page: 'preview', pathname: `/preview/${seed.id}?version=${encodeURIComponent(seedVersion.id)}`, auth: 'owner',
    marker: 'document.readyState==="complete" && document.querySelector("iframe") !== null',
    extra: previewExtra,
  })
}
const combos = [
  { vp: VIEWPORTS[0], theme: 'light', lang: 'zh' },
  { vp: VIEWPORTS[1], theme: 'dark', lang: 'en' },
  { vp: VIEWPORTS[2], theme: 'light', lang: 'zh' },
  { vp: VIEWPORTS[2], theme: 'dark', lang: 'en' },
]
for (const combo of combos) {
  for (const p of authPages) {
    screenshots.push(await capture({ ...p, ...combo }))
  }
}

// 3) 320 认证页关键动作：Studio 新建作品对话框
for (const combo of [{ vp: VIEWPORTS[2], theme: 'light', lang: 'zh' }, { vp: VIEWPORTS[2], theme: 'dark', lang: 'en' }]) {
  screenshots.push(await capture({
    page: 'studio-create', pathname: '/studio?create=1', auth: 'owner', ...combo,
    marker: 'location.pathname==="/studio" && (document.querySelector(\'[role="dialog"]\') !== null || document.querySelector(\'form\') !== null)',
  }))
}

// 4) 独立预览站真实票据：HTTP 200 + CSP sandbox + nosniff（iframe 已在上方真实渲染校验）
asUser(owner.cookies)
let previewTicketUrl = ''
{
  const t = await http('POST', `/api/works/${seed.id}/versions/${seedVersion.id}/preview-ticket`, {}, { 'X-CSRF-Token': owner.csrf })
  const url = t.json?.url
  previewTicketUrl = url || ''
  check('BROWSER-PREVIEW-TICKET-ISSUE', 'owner 可签发预览票据（200）', t.status === 200 && !!url, `status=${t.status}`)
  if (url) {
    const r = await http('GET', url)
    const csp = r.headers.get('content-security-policy') || ''
    check('BROWSER-PREVIEW-TICKET-200', '独立预览站票据可兑换（200）', r.status === 200, `status=${r.status}`)
    check('BROWSER-PREVIEW-CSP', '预览响应 CSP 含 sandbox', /sandbox/i.test(csp), csp.slice(0, 200))
    check('BROWSER-PREVIEW-NOSNIFF', '预览响应带 nosniff', (r.headers.get('content-type-options') || r.headers.get('x-content-type-options') || '').toLowerCase().includes('nosniff'))
    check('BROWSER-PREVIEW-CONTENT', '预览票据响应体非空（真实内容）', r.text.length > 20, `len=${r.text.length}`)
  }
}

// 5) 截图数量/证据断言
check('BROWSER-SCREENSHOT-COUNT', `截图数量 >= 48（实际 ${screenshots.length}）`, screenshots.length >= 48, String(screenshots.length))

// 清理 Issue 夹具（owner 软删除；失败不影响主断言但记录）
if (issueID) {
  asUser(owner.cookies)
  const del = await http('DELETE', `/api/works/${seed.id}/issues/${issueNumber}`, undefined, { 'X-CSRF-Token': owner.csrf })
  check('BROWSER-ISSUE-CLEANUP', '清理 Issue 详情夹具', del.status === 200 || del.status === 204, `status=${del.status}`)
}

console.log(`BROWSER-SUMMARY pass=${PASS} fail=${FAIL} screenshots=${screenshots.length} cspViolations=${failures.filter((f) => f.endsWith('-csp')).length} consoleErrors=${failures.filter((f) => f.endsWith('-console')).length}`)

// 清理
try { await cdp.send('Browser.close') } catch {}
chrome.kill('SIGKILL')
await rm(profile, { recursive: true, force: true }).catch(() => {})
process.exit(FAIL === 0 ? 0 : 1)
