const port = 9223
const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()
const target = list.find(t => t.type === 'page')
const ws = new WebSocket(target.webSocketDebuggerUrl)
let nextId = 0; const pending = new Map()
ws.onmessage = ev => { const m = JSON.parse(ev.data); if (m.id && pending.has(m.id)) { const p=pending.get(m.id); pending.delete(m.id); m.error?p.reject(new Error(JSON.stringify(m.error))):p.resolve(m.result) } }
await new Promise((res,rej)=>{ws.onopen=res;ws.onerror=rej})
const send=(method,params={})=>new Promise((resolve,reject)=>{const id=++nextId;pending.set(id,{resolve,reject});ws.send(JSON.stringify({id,method,params}))})
const sleep=ms=>new Promise(r=>setTimeout(r,ms))
const evalJs=async (expr, awaitPromise=false)=>{const r=await send('Runtime.evaluate',{expression:expr,awaitPromise,returnByValue:true}); if(r.exceptionDetails) throw new Error(r.exceptionDetails.text); return r.result.value}
await send('Network.enable'); await send('Page.enable'); await send('Runtime.enable')
for (const [name,value] of Object.entries(JSON.parse(process.env.P3_COOKIES))) await send('Network.setCookie',{name,value,url:'http://localhost:18080/',path:'/',httpOnly:name==='yaji_session',secure:false})
await send('Page.navigate',{url:'http://localhost:18080/studio/works/wk_seedridge'}); await sleep(1800)
// 打开“公开安装量”Select
const trigger = await evalJs(`(() => { const b=[...document.querySelectorAll('button')].find(x=>x.textContent.trim()==='公开显示'); if(!b) return 'no-trigger'; b.click(); return 'clicked'; })()`)
console.log('trigger', trigger)
await sleep(400)
const opened = await evalJs(`document.body.innerText.includes('仅自己/管理员可见')`)
console.log('options open', opened)
// Radix 选项在 portal 中，按文本点击
const option = await evalJs(`(() => { const el=[...document.querySelectorAll('[role="option"]')].find(x=>x.textContent.includes('仅自己/管理员可见')); if(!el) return 'no-option'; el.click(); return 'clicked-option'; })()`)
console.log('option', option)
await sleep(400)
// 找到保存按钮并点击（若禁用会在此暴露）
const save = await evalJs(`(() => { const b=[...document.querySelectorAll('button')].find(x=>x.textContent.trim()==='保存作品设置'); if(!b) return 'no-save'; if(b.disabled) return 'disabled'; b.click(); return 'clicked-save'; })()`)
console.log('save', save)
await sleep(1200)
const status = await evalJs(`(async()=>{ const r=await fetch('/api/works/wk_seedridge',{credentials:'include'}); const d=await r.json(); return JSON.stringify({status:r.status,showInstallCount:d.work?.showInstallCount,title:d.work?.title}); })()`, true)
console.log('api', status)
const text = await evalJs(`document.body.innerText`)
console.log('ui-has-hidden', text.includes('仅自己/管理员可见'))
ws.close()
