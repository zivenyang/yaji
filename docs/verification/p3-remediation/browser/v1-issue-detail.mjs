const port=9223; const list=await (await fetch(`http://127.0.0.1:${port}/json/list`)).json(); const target=list.find(t=>t.type==='page'); const ws=new WebSocket(target.webSocketDebuggerUrl)
let nextId=0; const pending=new Map(); const reqs=[]
ws.onmessage=ev=>{const m=JSON.parse(ev.data); if(m.method==='Network.requestWillBeSent'&&m.params.request.url.includes('/api/works/wk_seedridge')) reqs.push(m.params.request); if(m.id&&pending.has(m.id)){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(new Error(JSON.stringify(m.error))):p.resolve(m.result)}}
await new Promise((res,rej)=>{ws.onopen=res;ws.onerror=rej}); const send=(method,params={})=>new Promise((resolve,reject)=>{const id=++nextId;pending.set(id,{resolve,reject});ws.send(JSON.stringify({id,method,params}))}); const sleep=ms=>new Promise(r=>setTimeout(r,ms)); const evalJs=async(expr,awaitPromise=false)=>{const r=await send('Runtime.evaluate',{expression:expr,awaitPromise,returnByValue:true}); return r.result.value}
await send('Network.enable'); await send('Page.enable'); await send('Runtime.enable')
await send('Network.setUserAgentOverride',{userAgent:'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36'})
for (const [name,value] of Object.entries(JSON.parse(process.env.P3_COOKIES))) await send('Network.setCookie',{name,value,url:'http://localhost:18080/',path:'/',httpOnly:name==='yaji_session',secure:false})
await send('Page.navigate',{url:'http://localhost:18080/works/wk_seedridge/issues'}); await sleep(1800)
console.log('issues-url', await evalJs('location.pathname'))
const links=await evalJs(`JSON.stringify([...document.querySelectorAll('a[href]')].map(a=>({href:a.getAttribute('href'),text:a.textContent.trim()})).filter(x=>x.text.includes('返回')||x.href==='/works/wk_seedridge'))`)
console.log('links',links)
const clicked=await evalJs(`(()=>{const a=[...document.querySelectorAll('a[href="/works/wk_seedridge"]')][0]; if(!a)return 'no-detail-link'; a.click(); return 'clicked';})()`)
console.log('clicked',clicked); await sleep(2000)
console.log('url', await evalJs('location.pathname'))
for (const r of reqs) console.log('REQ',JSON.stringify({url:r.url,headers:r.headers}))
ws.close()
