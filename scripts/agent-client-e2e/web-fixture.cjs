// Helpers for the isolated local Chrome acceptance scripts.
const assert = require('node:assert/strict')
const { join } = require('node:path')
const { GA_BASE_URL: origin, GA_INSTANCE_ID: instance } = process.env
const shots = process.env.RC10_SHOTS || process.env.RC9_SHOTS

async function contextFor(browser, viewport, user) {
  const ctx = await browser.newContext({ viewport, baseURL: origin, locale: 'zh-CN', serviceWorkers: 'block' })
  ctx.setDefaultTimeout(10000)
  await ctx.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  const session = await (await ctx.request.get('/api/auth/session', { maxRedirects: 0 })).json()
  assert.equal(session.instance.id, instance)
  assert.equal(session.instance.publishReview, 'auto')
  if (!user) return { ctx }
  const csrfToken = await platformLogin(ctx, user)
  const write = async (method, path, data, multipart) => {
    const response = await ctx.request.fetch(path, {
      method, data, multipart, maxRedirects: 0,
      headers: { Origin: origin, 'X-CSRF-Token': csrfToken },
    })
    assert.ok(response.ok(), 'HTTP ' + response.status())
    return response.json()
  }
  return { ctx, write }
}

async function checkView(page, name) {
  assert.equal(new URL(page.url()).origin, origin)
  assert.match(await page.title(), /雅集|Yaji/i)
  assert.equal(await page.locator('vite-error-overlay').count(), 0)
  assert.ok(await page.evaluate(() => {
    const dialog = document.querySelector('[role="dialog"]')
    return document.documentElement.scrollWidth <= innerWidth && (!dialog || (
      dialog.scrollWidth <= dialog.clientWidth + 1 && dialog.getBoundingClientRect().bottom <= innerHeight + 1
    ))
  }))
  if (shots) await page.locator('img').evaluateAll(images => Promise.all(images.filter(image => {
    const box = image.getBoundingClientRect()
    return box.top < innerHeight && box.bottom > 0
  }).map(image => image.decode().catch(() => {}))))
  if (shots) await page.screenshot({ path: join(shots, page.viewportSize().width + '-' + name + '.png'), animations: 'disabled' })
}

async function platformLogin(ctx, user) {
  const issuer = process.env.YAJI_TEST_ISSUER
  assert.match(issuer, /^https:\/\/localhost:\d+$/)
  const index = {linjian: 1, mingjing: 2, admin: 3, suran: 4}[user]
  assert.ok(index)
  await ctx.addCookies(['sub','sid'].map(name => ({ name, url:issuer, httpOnly:true,secure:true,
    value:name==='sub'?'11111111-1111-4111-8111-11111111111'+index:require('node:crypto').randomUUID() })))
  const res = await ctx.request.get('/api/auth/oidc/start')
  assert.equal(res.status(),200)
  const auth = await (await ctx.request.get('/api/auth/session')).json()
  assert.ok(auth.user && auth.csrfToken)
  return auth.csrfToken
}
module.exports = { contextFor, checkView, platformLogin }
