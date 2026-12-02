const port = 9223
const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()
const target = list.find(t => t.type === 'page')
const ws = new WebSocket(target.webSocketDebuggerUrl)
let nextId=0; const pending=new Map()
ws.onmessage=ev=>{const m=JSON.parse(ev.data);if(m.id&&pending.has(m.id)){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(new Error(JSON.stringify(m.error))):p.resolve(m.result)}}
await new Promise((res,rej)=>{ws.onopen=res;ws.onerror=rej})
const send=(method,params={})=>new Promise((resolve,reject)=>{const id=++nextId;pending.set(id,{resolve,reject});ws.send(JSON.stringify({id,method,params}))})
const sleep=ms=>new Promise(r=>setTimeout(r,ms))
await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
await send('Page.navigate',{url:'http://localhost:18080/studio/works/wk_seedridge'}); await sleep(1800)
await send('Runtime.evaluate',{expression:`[...document.querySelectorAll('*')].find(e=>e.textContent.trim()==='公开安装量')?.scrollIntoView({block:'center'})`})
await sleep(400)
const shot=await send('Page.captureScreenshot',{format:'png',fromSurface:true})
const fs=await import('node:fs/promises')
const out='/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p3-analytics/docs/verification/p3-remediation/studio-show-install-count-1440.png'
await fs.writeFile(out,Buffer.from(shot.data,'base64'))
console.log(out)
ws.close()
