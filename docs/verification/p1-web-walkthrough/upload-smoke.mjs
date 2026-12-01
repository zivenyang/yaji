import { writeFile } from 'node:fs/promises'

const BASE = process.env.BASE ?? 'http://127.0.0.1:8787'
const OUT = '/tmp/yaji-walkthrough/shots'
const CDP = 'http://127.0.0.1:9222'

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
const targets = await (await fetch(`${CDP}/json/list`)).json()
const target = targets.find(item => item.type === 'page')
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
  if (message.method === 'Runtime.exceptionThrown') errors.push(message.params.exceptionDetails?.text ?? 'exception')
  if (message.method === 'Log.entryAdded' && message.params.entry.level === 'error') errors.push(message.params.entry.text)
  for (const listener of listeners.get(message.method) ?? []) listener(message.params)
}
function send(method, params = {}) {
  return new Promise((resolve, reject) => {
    const id = ++messageId
    pending.set(id, message => message.error ? reject(new Error(`${method}: ${message.error.message}`)) : resolve(message.result))
    ws.send(JSON.stringify({ id, method, params }))
  })
}
function once(method, timeout = 15000) {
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
async function waitFor(expression, label, timeout = 20000) {
  const deadline = Date.now() + timeout
  while (Date.now() < deadline) {
    if (await evaluate(expression)) return true
    await sleep(150)
  }
  throw new Error(`timeout waiting for ${label}`)
}
async function screenshot(name) {
  const { data } = await send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false })
  await writeFile(`${OUT}/${name}.png`, Buffer.from(data, 'base64'))
  console.log('shot', name)
}

await send('Page.enable')
await send('Runtime.enable')
await send('Log.enable')
await send('DOM.enable')
await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false })
await send('Page.navigate', { url: `${BASE}/` })
await once('Page.loadEventFired').catch(() => {})
await evaluate(`localStorage.setItem('yaji.theme','light'); localStorage.setItem('yaji.lang','zh-CN'); true`)
const loaded = once('Page.loadEventFired').catch(() => {})
await send('Page.navigate', { url: `${BASE}/studio/works/wk_studio` })
await loaded
await waitFor(`document.querySelector('#artifact-file') !== null`, 'upload form')
await sleep(600)

const { root } = await send('DOM.getDocument', { depth: -1 })
const { nodeId } = await send('DOM.querySelector', { nodeId: root.nodeId, selector: '#artifact-file' })
if (!nodeId) throw new Error('file input not found')
await send('DOM.setFileInputFiles', { nodeId, files: ['/tmp/yaji-walkthrough/upload/a.txt', '/tmp/yaji-walkthrough/upload/b.txt'] })
await sleep(300)
const selected = await evaluate(`document.body.innerText.includes('已选择 2 个文件')`)
console.log('files selected in UI:', selected)

await evaluate(`(() => { const el = document.querySelector('#artifact-notes'); const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set; setter.call(el, '分片上传浏览器冒烟'); el.dispatchEvent(new Event('input', { bubbles: true })); return el.value })()`)
await sleep(200)
await evaluate(`(() => { const button = [...document.querySelectorAll('button')].find(node => node.textContent.includes('上传并校验')); if (!button) return false; button.click(); return true })()`)
await sleep(700)
const progressVisible = await evaluate(`document.body.innerText.includes('正在上传第') || document.body.innerText.includes('已上传')`)
await screenshot('40-upload-progress-1440-light-zh')
await waitFor(`document.body.innerText.includes('已上传并通过校验')`, 'upload success', 30000)
await screenshot('41-upload-success-1440-light-zh')
const sessions = await evaluate(`Object.keys(localStorage).filter(key => key.startsWith('yaji.upload.'))`)
const notice = await evaluate(`document.body.innerText.includes('已识别为：')`)
console.log(JSON.stringify({ progressVisible, sessions, recognitionVisible: notice, errors }))
ws.close()
