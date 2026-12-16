// 雅集 OAuth 同意页浏览器回归（Chrome CDP，无需 Playwright）。
//
// 背景：授权页 CSP 为 form-action 'self'，而同意表单 POST 后 302 到 OAuth
// 客户端注册的 loopback callback（如 http://localhost:8000/...）。Chrome 把
// 302 重定向目标也纳入 form-action 检查，跨端口 loopback 即非同源，整单被拦截。
// 现行交互：页面内同源 fetch 提交（X-Yaji-Consent-Mode: navigate）拿到 JSON
// redirect_url，再 window.location.assign 做顶层导航（form-action 不约束导航）。
//
// 本脚本用真实 Chrome 点击「同意并授权 / 拒绝」，断言：
//   1. 授权页 CSP 仍是 form-action 'self'（不放宽策略）；
//   2. 页面无任何 CSP violation；
//   3. 顶层导航落地 loopback callback，code/state（或 access_denied）正确；
//   4. 可选：授权码兑换 token 并完成 /mcp initialize（Bearer）。
//
// 用法：
//   YAJI_DEV_PASSWORD=... node scripts/oauth-consent-browser.mjs \
//     [--base http://localhost:18080] [--user linjian] [--password ...] \
//     [--decision approve|deny] [--session] [--wrong-first] [--token] \
//     [--out /tmp/yaji-oauth-consent.json]
//
// --session：先用 API 登录把会话 Cookie 注入 Chrome，覆盖“已登录雅集”路径；
// --wrong-first：先提交错误密码，确认内联错误且页面可重试；
// --token：同意后继续 token 兑换与 /mcp initialize（resource 默认 <base>/mcp）。
//
// 依赖：本机 Chrome、Node 24+（内置 WebSocket）、运行中的雅集实例与开发账号。
// 退出码：0 PASS；1 FAIL/ERROR；2 前置失败（注册客户端/缺凭据）。输出不含
// 授权码、state 或 token 明文。
import { spawn } from 'node:child_process'
import { mkdtemp, readFile, rm, mkdir, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import http from 'node:http'
import crypto from 'node:crypto'

function arg(name, def = '') {
  const i = process.argv.indexOf(`--${name}`)
  return i >= 0 ? process.argv[i + 1] : def
}
const BASE = arg('base', process.env.YAJI_CONSENT_BASE_URL || 'http://localhost:18080').replace(/\/$/, '')
const USER = arg('user', process.env.YAJI_DEV_USER || 'linjian')
const PASSWORD = arg('password', process.env.YAJI_DEV_PASSWORD || '')
const DECISION = arg('decision', 'approve')
let RESOURCE = arg('resource', '')
const DO_TOKEN = process.argv.includes('--token')
const WRONG_FIRST = process.argv.includes('--wrong-first')
const SESSION = process.argv.includes('--session')
const OUT = arg('out', '/tmp/yaji-oauth-consent.json')
const CHROME = process.env.CHROME_BIN || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const redact = (s) => String(s || '').replace(/([?&](state|code|access_token|refresh_token)=)[^&\s"']+/g, '$1<redacted>')
const redactReport = (value) => {
  if (typeof value === 'string') return redact(value)
  if (Array.isArray(value)) return value.map(redactReport)
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, redactReport(item)]))
  }
  return value
}

const verifier = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789'
const challenge = crypto.createHash('sha256').update(verifier).digest('base64url')
const state = 'csp-state-' + crypto.randomBytes(6).toString('hex')
const result = { base: BASE, decision: DECISION, checks: {}, console: [], csp: [], requests: [] }
if (!PASSWORD) {
  console.error('缺少 YAJI_DEV_PASSWORD（或 --password）')
  process.exit(2)
}

// ---------- 1. 回调监听器（临时端口） ----------
const hits = []
const callbackServer = http.createServer((req, res) => {
  hits.push(req.url)
  res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' })
  res.end('yaji callback ok')
})
await new Promise((resolve, reject) => {
  callbackServer.once('error', reject)
  callbackServer.listen(Number(arg('redirect-port', '0')), resolve)
})
const REDIRECT_PORT = callbackServer.address().port
const redirectURI = `http://localhost:${REDIRECT_PORT}/callback`
result.redirectURI = redirectURI
result.checks.callbackListening = `http://localhost:${REDIRECT_PORT}`

// ---------- 2. DCR 注册客户端 ----------
const reg = await fetch(`${BASE}/oauth/register`, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({
    client_name: 'csp-browser-e2e',
    redirect_uris: [redirectURI],
    token_endpoint_auth_method: 'none',
    scope: 'yaji:read',
  }),
})
const regBody = await reg.json()
result.checks.register = reg.status
if (reg.status !== 201) {
  console.error(JSON.stringify({ error: 'register failed', status: reg.status, body: regBody }))
  callbackServer.close()
  process.exit(2)
}
const clientID = regBody.client_id

// ---------- 3. Chrome + CDP ----------
const profile = await mkdtemp(path.join(tmpdir(), 'yaji-csp-chrome-'))
const chrome = spawn(CHROME, [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--hide-scrollbars', '--mute-audio', '--no-sandbox',
  '--remote-debugging-port=0', `--user-data-dir=${profile}`, 'about:blank',
], { stdio: ['ignore', 'ignore', 'pipe'] })
let chromeErr = ''
chrome.stderr.on('data', (d) => { chromeErr += d.toString() })
async function waitPort() {
  const file = path.join(profile, 'DevToolsActivePort')
  for (let i = 0; i < 120; i++) {
    try {
      const txt = (await readFile(file, 'utf8')).trim().split('\n')
      if (Number(txt[0])) return Number(txt[0])
    } catch {}
    await new Promise((r) => setTimeout(r, 100))
  }
  throw new Error('DevToolsActivePort missing: ' + chromeErr.slice(0, 300))
}
const drPort = await waitPort()
let target = null
for (let i = 0; i < 50 && !target; i++) {
  const r = await fetch(`http://127.0.0.1:${drPort}/json/new?about:blank`, { method: 'PUT' })
  if (r.ok) target = await r.json()
  else await new Promise((r) => setTimeout(r, 100))
}
class CDP {
  constructor(ws) {
    this.ws = ws; this.id = 0; this.pending = new Map(); this.listeners = new Map()
    ws.onmessage = (ev) => {
      const msg = JSON.parse(ev.data)
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id)
        this.pending.delete(msg.id)
        msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result)
      } else if (msg.method) {
        for (const fn of this.listeners.get(msg.method) || []) fn(msg.params)
      }
    }
  }
  static async connect(url) {
    const ws = new WebSocket(url)
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = () => rej(new Error('ws error')) })
    return new CDP(ws)
  }
  on(m, fn) { if (!this.listeners.has(m)) this.listeners.set(m, []); this.listeners.get(m).push(fn) }
  send(method, params = {}, timeout = 30000) {
    const id = ++this.id
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject })
      this.ws.send(JSON.stringify({ id, method, params }))
      setTimeout(() => { if (this.pending.delete(id)) reject(new Error('cdp timeout ' + method)) }, timeout)
    })
  }
}
const cdp = await CDP.connect(target.webSocketDebuggerUrl)
await cdp.send('Page.enable')
await cdp.send('Runtime.enable')
await cdp.send('Log.enable')
await cdp.send('Network.enable')
await cdp.send('Page.addScriptToEvaluateOnNewDocument', {
  source: `window.__cspViolations = [];
document.addEventListener('securitypolicyviolation', function (e) {
  window.__cspViolations.push({ directive: e.violatedDirective, blocked: e.blockedURI, source: e.sourceFile, line: e.lineNumber, disposition: e.disposition });
});`,
})
cdp.on('Runtime.consoleAPICalled', (p) => {
  if (p.type === 'error' || p.type === 'warning') {
    const text = (p.args || []).map((a) => a.value ?? a.description ?? '').join(' ')
    result.console.push(`[${p.type}] ${text}`.slice(0, 500))
  }
})
cdp.on('Runtime.exceptionThrown', (p) => {
  result.console.push('[uncaught] ' + (p.exceptionDetails?.exception?.description || p.exceptionDetails?.text || '').slice(0, 500))
})
cdp.on('Log.entryAdded', (p) => {
  const e = p.entry || {}
  const text = e.text || ''
  if (/Content Security Policy|CSP|violat|Refused to (send|load|execute)/i.test(text) || e.source === 'security') {
    result.csp.push({ source: e.source, level: e.level, text: text.slice(0, 600) })
  } else if (e.level === 'error') {
    result.console.push('[log] ' + text.slice(0, 500))
  }
})
cdp.on('Network.responseReceived', (p) => {
  const r = p.response || {}
  if ((r.url || '').includes('/oauth/authorize') && (r.mimeType || '').includes('html')) {
    const csp = r.headers?.['Content-Security-Policy'] || r.headers?.['content-security-policy'] || ''
    if (csp) result.pageCSP = csp
  }
})
cdp.on('Network.requestWillBeSent', (p) => {
  const u = p.request?.url || ''
  if (u.includes('/oauth/') || u.includes('/callback')) {
    result.requests.push({ method: p.request?.method, url: redact(u) })
  }
})
cdp.on('Page.frameNavigated', (p) => {
  if (!p.frame?.parentId && p.frame?.url && p.frame.url !== 'about:blank') {
    result.requests.push({ navigated: true, url: redact(p.frame.url) })
  }
})

const authQuery = {
  response_type: 'code', client_id: clientID, redirect_uri: redirectURI,
  state, code_challenge: challenge, code_challenge_method: 'S256', scope: 'yaji:read',
}
if (DO_TOKEN && !RESOURCE) RESOURCE = `${BASE}/mcp`
if (RESOURCE) authQuery.resource = RESOURCE
const authURL = `${BASE}/oauth/authorize?` + new URLSearchParams(authQuery)
result.checks.authorizeURL = redact(authURL.replace(/code_challenge=[^&]*/, 'code_challenge=<redacted>'))

const evalJSON = async (expression) => {
  const r = await cdp.send('Runtime.evaluate', { expression: 'JSON.stringify(' + expression + ')', returnByValue: true })
  return JSON.parse(r.result.value)
}
const fill = async (password) => {
  await cdp.send('Runtime.evaluate', {
    expression: `(() => {
      const u = document.querySelector('#username'); const p = document.querySelector('#password');
      if (u) { u.value = ${JSON.stringify(USER)}; }
      if (p) { p.value = ${JSON.stringify(password)}; }
      return true;
    })()`,
    returnByValue: true,
  })
}
const clickDecision = async () => {
  const r = await cdp.send('Runtime.evaluate', {
    expression: `(() => { const b = document.querySelector('button[value=${JSON.stringify(DECISION)}]'); if (!b) return 'no-button'; b.click(); return 'clicked'; })()`,
    returnByValue: true,
  })
  return r.result.value
}

try {
  if (SESSION) {
    // 已登录雅集的真实路径：先把 API 会话 Cookie 注入浏览器，再打开授权页。
    const login = await fetch(`${BASE}/api/auth/login`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: USER, password: PASSWORD }),
    })
    result.checks.login = login.status
    const setCookies = login.headers.getSetCookie?.() || []
    for (const sc of setCookies) {
      const pair = sc.split(';')[0]
      const i = pair.indexOf('=')
      if (i <= 0) continue
      await cdp.send('Network.setCookie', { name: pair.slice(0, i), value: pair.slice(i + 1), url: BASE })
    }
    result.checks.sessionCookies = setCookies.length
  }
  await cdp.send('Page.navigate', { url: authURL })
  await new Promise((r) => setTimeout(r, 1500))
  result.page = await evalJSON(`({ url: location.href, title: document.title, hasForm: !!document.querySelector('form'), hasUser: !!document.querySelector('#username'), hasApprove: !!document.querySelector('button[value="approve"]'), text: (document.body?.innerText||'').slice(0,200) })`)
  result.checks.loggedInPage = result.page.hasUser === false
  if (WRONG_FIRST) {
    await fill('definitely-wrong-password')
    result.checks.clickWrong = await clickDecision()
    await new Promise((r) => setTimeout(r, 2500))
    const afterError = await evalJSON(`({ url: location.href, text: (document.body?.innerText||'') })`)
    result.checks.errorInlineShown = afterError.text.includes('账号或密码不正确')
    result.checks.errorStayedOnPage = afterError.url.includes('/oauth/authorize')
    result.checks.errorStillHasForm = afterError.text.includes('同意并授权')
  }
  await fill(PASSWORD)
  result.checks.click = await clickDecision()
  await new Promise((r) => setTimeout(r, 5000))
  result.after = await evalJSON(`({ url: location.href, title: document.title, cspViolations: window.__cspViolations || [], body: (document.body?.innerText||'').slice(0,300) })`)
  result.callbackHits = hits.map(redact)
  const u = new URL(result.after.url)
  const landed = u.origin === `http://localhost:${REDIRECT_PORT}` && u.pathname === '/callback'
  result.checks.landedOnCallback = landed
  if (DECISION === 'approve') {
    result.checks.callbackHasCode = landed && !!u.searchParams.get('code')
    result.checks.callbackStateEcho = landed && u.searchParams.get('state') === state
  } else {
    result.checks.callbackError = landed ? u.searchParams.get('error') : null
    result.checks.callbackStateEcho = landed && u.searchParams.get('state') === state
  }
  result.checks.cspViolations = result.after.cspViolations.length + result.csp.length
  result.checks.formActionSelf = /form-action 'self'/.test(result.pageCSP || '')
  result.checks.formActionNotWidened = !(result.pageCSP || '').includes(`localhost:${REDIRECT_PORT}`)

  if (DO_TOKEN && result.checks.callbackHasCode) {
    const code = u.searchParams.get('code')
    const tokenForm = new URLSearchParams({
      grant_type: 'authorization_code', code, redirect_uri: redirectURI,
      client_id: clientID, code_verifier: verifier,
    })
    if (RESOURCE) tokenForm.set('resource', RESOURCE)
    const tok = await fetch(`${BASE}/oauth/token`, {
      method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: tokenForm,
    })
    const tokBody = await tok.json()
    result.checks.tokenExchange = tok.status
    result.checks.tokenHasAccess = !!tokBody.access_token
    if (tokBody.access_token) {
      const mcp = await fetch(`${BASE}/mcp`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Accept': 'application/json, text/event-stream',
          Authorization: 'Bearer ' + tokBody.access_token,
        },
        body: JSON.stringify({
          jsonrpc: '2.0', id: 1, method: 'initialize',
          params: { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'csp-e2e', version: '1.0' } },
        }),
      })
      result.checks.mcpInitialize = mcp.status
      const mcpText = await mcp.text()
      result.checks.mcpHasResult = /"result"/.test(mcpText)
    }
  }

  const approveOK = DECISION === 'approve'
    ? result.checks.landedOnCallback && result.checks.callbackHasCode && result.checks.callbackStateEcho
    : result.checks.landedOnCallback && result.checks.callbackError === 'access_denied' && result.checks.callbackStateEcho
  const extraOK = (!WRONG_FIRST || (result.checks.errorInlineShown && result.checks.errorStayedOnPage && result.checks.errorStillHasForm))
    && (!DO_TOKEN || (result.checks.tokenExchange === 200 && result.checks.tokenHasAccess && result.checks.mcpInitialize === 200 && result.checks.mcpHasResult))
  result.checks.verdict = approveOK && result.checks.cspViolations === 0 && extraOK && result.checks.formActionSelf && result.checks.formActionNotWidened ? 'PASS' : 'FAIL'
} catch (err) {
  result.error = String((err && err.stack) || err)
  result.checks.verdict = 'ERROR'
} finally {
  try { await cdp.send('Browser.close', {}, 3000) } catch {}
  try { chrome.kill('SIGKILL') } catch {}
  callbackServer.close()
  await rm(profile, { recursive: true, force: true }).catch(() => {})
}
await mkdir(path.dirname(OUT), { recursive: true })
await writeFile(OUT, JSON.stringify(redactReport(result), null, 2) + '\n')
console.log(JSON.stringify({
  verdict: result.checks.verdict,
  decision: DECISION,
  landedOnCallback: result.checks.landedOnCallback,
  callbackHasCode: result.checks.callbackHasCode,
  callbackError: result.checks.callbackError,
  callbackStateEcho: result.checks.callbackStateEcho,
  cspViolations: result.checks.cspViolations,
  formActionSelf: result.checks.formActionSelf,
  formActionNotWidened: result.checks.formActionNotWidened,
  csp: result.csp.slice(0, 3).map((x) => redact(x.text)),
  console: result.console.slice(0, 3).map(redact),
  wrongFirst: WRONG_FIRST ? { shown: result.checks.errorInlineShown, stayed: result.checks.errorStayedOnPage, form: result.checks.errorStillHasForm } : undefined,
  token: DO_TOKEN ? { exchange: result.checks.tokenExchange, hasAccess: result.checks.tokenHasAccess, mcp: result.checks.mcpInitialize, mcpResult: result.checks.mcpHasResult } : undefined,
  url: redact(result.after?.url),
  callbackHits: result.callbackHits?.length,
  error: redact(result.error),
}, null, 2))
process.exit(result.checks.verdict === 'PASS' ? 0 : 1)
