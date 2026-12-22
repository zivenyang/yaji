const assert = require('node:assert/strict')
const {chromium} = require('playwright-core')
const { GA_BASE_URL: origin, YAJI_TEST_ISSUER: issuer, YAJI_TEST_SPKI: pin } = process.env
async function run() {
  assert.match(origin, /^https:\/\/127\.0\.0\.1:\d+$/)
  assert.match(issuer, /^https:\/\/localhost:\d+$/)
  const browser = await chromium.launch({channel:'chrome', args:['--ignore-certificate-errors-spki-list='+pin]})
  try {
    const ctx = await browser.newContext({locale:'zh-CN',baseURL:origin})
    const page = await ctx.newPage()
    page.setDefaultTimeout(7000)
    const platform = async n => ctx.addCookies([
      {url:issuer,name:'sub',value:'11111111-1111-4111-8111-11111111111'+n,secure:true,httpOnly:true},
      {url:issuer,name:'sid',value:'browser'+n,secure:true,httpOnly:true},
    ])
    const session = async () => (await (await ctx.request.get('/api/auth/session')).json()).user
    await page.goto('/')
    assert.equal(await session(), null)
    await platform(1)
    await page.getByRole('button',{name:'登录',exact:true}).first().click()
    await page.getByRole('button',{name:'使用平台账号登录'}).click()
    await page.waitForLoadState('networkidle')
    const first = await session()
    assert.equal(first.role,'member')
    const {ctx: author, write} = await require('./web-fixture.cjs').contextFor(browser, {width:1100,height:800}, 'linjian')
    const {id} = await write('POST','/api/works',{title:'登录返回测试',kind:'doc',summary:'固定版本'})
    const path = '/api/works/'+id
    const {version} = await write('POST',path+'/versions',undefined,{
      semver:'1.0.0',notes:'固定版本',requirements:'[]',artifact:{name:'hello.md', mimeType:'text/markdown',buffer:Buffer.from('# 雅集')},
    })
    await write('POST',path+'/versions/'+version.id+'/publish',{})
    await write('PATCH',path,{visibility:'public'})
    await author.close()
    const target='/works/'+id+'?version='+version.id+'&tab=topics#issue'
    const link='/api/auth/oidc/start?return_to='+encodeURIComponent(target)
    await page.goto(link)
    assert.equal(page.url(),origin+target)
    await page.getByRole('heading',{name:'登录返回测试',exact:true}).first().waitFor()
    await platform(2)
    for (const action of ['取消','切换账号']) {
      await page.goto(link)
      assert.equal((await session()).id,first.id)
      await page.getByRole('button',{name:action,exact:true}).click()
      await page.waitForURL(origin+(action==='取消'?'/':target))
      assert.equal((await session()).id===first.id,action==='取消')
    }
    console.log('Chrome PASS anonymous, login, deep link, cancel, switch')
  } finally {await browser.close()}
}
run().catch(e=>{console.error(e.name, e.stack?.match(/m2-web.cjs:\d+/)?.[0]);process.exitCode=1})
