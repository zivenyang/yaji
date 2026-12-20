// Build web/dist first. With playwright-core and Chrome available, run:
// bash scripts/ga-isolated-stack.sh run --role rc9web -- node scripts/agent-client-e2e/rc9-web.cjs
const assert = require('node:assert/strict')
const { randomUUID } = require('node:crypto')
const { join } = require('node:path')
const { chromium } = require('playwright-core')
const { GA_BASE_URL: origin, GA_INSTANCE_ID: instance, GA_DEV_PASSWORD: password, RC9_SHOTS: shots } = process.env
const button = (root, name) => root.getByRole('button', { name, exact: true })
const payload = prompt => JSON.parse(prompt.slice(prompt.indexOf('\n{')))
let step = 'isolation'

async function contextFor(browser, viewport, user) {
  const ctx = await browser.newContext({ viewport, baseURL: origin, locale: 'zh-CN', serviceWorkers: 'block' })
  ctx.setDefaultTimeout(10000)
  await ctx.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  const session = await (await ctx.request.get('/api/auth/session', { maxRedirects: 0 })).json()
  assert.equal(session.instance.id, instance)
  assert.equal(session.instance.publishReview, 'auto')
  if (!user) return { ctx }
  const login = await ctx.request.post('/api/auth/login', { data: { username: user, password }, maxRedirects: 0 })
  assert.equal(login.status(), 200)
  const { csrfToken } = await login.json()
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

async function create(write, title, creation, publish) {
  const { id, visibility } = await write('POST', '/api/works', { title, summary: '虚构的城市观察记录', kind: 'doc', tags: ['自然'] })
  assert.equal(visibility, 'private')
  const path = '/api/works/' + id
  const { version } = await write('POST', path + '/versions', undefined, {
    semver: '1.0.0', creation: JSON.stringify(creation),
    artifact: { name: 'walk.md', mimeType: 'text/markdown', buffer: Buffer.from('# ' + title + '\n\n沿河向北走到银杏树下。') },
  })
  const target = path + '/versions/' + version.id
  if (publish) {
    const legal = await write('PATCH', target, {
      license: { kind: 'spdx', id: 'MIT' }, copyright: { holder: '隔离验收', years: '2026', notice: '© 2026 隔离验收' },
    })
    if (legal.version.licenseConfirmationRequired) await write('POST', target + '/license-confirmation', { reason: '虚构作品测试' })
    assert.equal((await write('POST', target + '/publish', {})).version.status, 'published')
    assert.equal((await write('PATCH', path, { visibility: 'public' })).visibility, 'public')
  }
  return { title, id, path, target, versionId: version.id }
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

async function exercise(browser, viewport) {
  step = 'fixture'
  const owner = await contextFor(browser, viewport, 'linjian')
  const label = viewport.width > 500 ? '河岸' : '山间'
  const task = '把一段观察笔记整理成散步路线'
  const method = await create(owner.write, label + '漫步指南', {
    capability: { task, input: '一段步行记录', output: '一条散步路线', usage: '仅供核对的方法说明' },
  }, true)
  const headline = '黄昏里的三处停留'
  const source = await create(owner.write, label + '的银杏小径', {
    showcase: { headline, examples: [
      { label: '清晨', before: '桥头', after: '看一场日出' },
      { label: '黄昏', before: '河堤', after: '在银杏树下听落叶的声音' },
    ] }, relations: [{ kind: 'created_with', versionId: method.versionId }],
  }, true)
  const note = '把这条路线改成一封给朋友的邀请信。' + randomUUID().slice(0, 8)
  const pin = { origin, workId: source.id, versionId: source.versionId, methodVersionId: method.versionId, exampleNumber: 2 }
  const expected = [['inspired_by', source.versionId, 2], ['created_with', method.versionId, undefined]]
  const counts = { pageErrors: 0, consoleErrors: 0, leaks: 0, previews: 0, unexpectedWrites: 0 }
  let copied = ''
  async function open(ctx) {
    const page = await ctx.newPage()
    page.on('pageerror', () => counts.pageErrors++)
    page.on('console', message => {
      if (message.type() !== 'error' && message.type() !== 'warning') return
      if (['lost-source', 'stale-return'].includes(step) && message.text().includes('404')) return
      counts.consoleErrors++
    })
    page.on('request', req => {
      const url = new URL(req.url())
      const content = req.url() + (req.postData() ?? '')
      if (content.includes(note) || content.includes(encodeURIComponent(note))) counts.leaks++
      if (url.pathname.endsWith('/reuse/preview')) {
        counts.previews++
        if (req.method() !== 'GET' || url.pathname !== source.target + '/reuse/preview' ||
          url.searchParams.size !== 3 || url.searchParams.get('origin') !== origin ||
          url.searchParams.get('methodVersionId') !== pin.methodVersionId || url.searchParams.get('exampleNumber') !== '2') counts.leaks++
      }
      if (url.pathname.startsWith('/api/') && !['GET', 'HEAD'].includes(req.method())) counts.unexpectedWrites++
    })
    // Capture only the text sent to writeText. Never read or replace the host clipboard.
    await page.exposeFunction('captureRequest', text => { copied = text })
    await page.addInitScript(() => Object.defineProperty(navigator.clipboard, 'writeText', { value: text => window.captureRequest(text) }))
    await page.goto('/')
    return page
  }

  step = 'method-list'
  const guest = await contextFor(browser, viewport)
  const page = await open(guest.ctx)
  async function discover(mode, item, caption) {
    const selector = '[data-creation-view="' + mode + '"]'
    await page.locator(selector).click()
    await page.locator(selector + '[aria-current="page"]').waitFor()
    assert.equal(new URL(page.url()).searchParams.get('creation'), mode)
    const tile = page.locator('#feed-work-' + item.id)
    await tile.waitFor()
    assert.equal(new URL(await tile.getAttribute('href'), origin).searchParams.get('version'), item.versionId)
    await page.locator('.art-grid').getByText(caption, { exact: true }).first().waitFor()
    await checkView(page, mode)
    return tile
  }
  const methodTile = await discover('method', method, task)
  const search = page.getByRole('searchbox')
  await search.fill('一段步行记录')
  await search.press('Enter')
  await page.waitForURL(url => url.searchParams.get('q') === '一段步行记录' && url.searchParams.get('creation') === 'method')
  await methodTile.click()
  await page.waitForURL(url => url.searchParams.get('version') === method.versionId)
  await page.locator('[data-back-to-feed]').click()
  await page.waitForURL(url => url.searchParams.get('q') === '一段步行记录' && url.searchParams.get('creation') === 'method')
  await search.fill('')
  await search.press('Enter')
  await page.waitForURL(url => !url.searchParams.has('q') && url.searchParams.get('creation') === 'method')
  await methodTile.waitFor()
  assert.equal(await page.locator('#feed-work-' + source.id).count(), 0)
  step = 'result-list'
  const tile = await discover('result', source, headline)
  await page.reload()
  await tile.click()
  await button(page, '我也做一份').click()
  assert.equal(new URL(page.url()).searchParams.get('version'), source.versionId)
  const dialog = page.getByRole('dialog')
  await dialog.locator('#brief-changes').fill(note)
  await dialog.locator('.brief-license').getByText(method.title, { exact: true }).waitFor()
  await checkView(page, 'handoff')
  await button(dialog, '两种方案').click()
  await dialog.getByText('调整创作要求', { exact: true }).click()
  await dialog.locator('select').first().selectOption('2')
  step = 'plan'
  await button(dialog, '预览指令').click()
  await dialog.locator('.reuse-credits').waitFor()
  const instructions = await dialog.locator('textarea[readonly]').inputValue()
  assert.deepEqual(payload(instructions), { reuse: pin, brief: { goal: 'plan', changes: note } })
  assert.doesNotMatch(instructions, /在银杏树下听落叶的声音|仅供核对的方法说明|walk\.md/)
  assert.equal(await dialog.locator('.reuse-credits a').count(), 2)
  assert.match(await dialog.locator('.reuse-credits').innerText(), /MIT/)
  await checkView(page, 'plan')
  await button(dialog, '复制给 Agent').click()
  await dialog.getByText('指令已复制', { exact: true }).waitFor()
  assert.equal(copied, instructions)
  assert.equal(await button(dialog, '核对创作来源').count(), 0)
  step = 'draft'
  await button(dialog, '返回修改').click()
  await button(dialog, '本地草稿').click()
  await button(dialog, '复制给 Agent').click()
  await dialog.getByText('指令已复制', { exact: true }).waitFor()
  const handoff = copied
  assert.deepEqual(payload(handoff), { reuse: pin, brief: { goal: 'draft', changes: note } })
  await button(dialog, '核对创作来源').click()
  await button(dialog, '复制回流指令').waitFor()
  await button(dialog, '返回').click()
  step = 'stale-return'
  await owner.write('PATCH', method.path, { allowDownload: false })
  await button(dialog, '核对创作来源').click()
  await dialog.getByRole('alert').waitFor()
  assert.equal(await button(dialog, '复制回流指令').count(), 0)
  await button(dialog, '返回').click()
  await owner.write('PATCH', method.path, { allowDownload: true })
  step = 'draft'
  await button(dialog, '核对创作来源').click()
  await button(dialog, '复制回流指令').waitFor()
  await guest.ctx.close()

  step = 'new-session'
  const maker = await contextFor(browser, viewport, 'mingjing')
  const next = await open(maker.ctx)
  const review = next.getByRole('dialog')
  await button(next, '发作品').click()
  await button(review, '我用雅集作品做了新作').click()
  await review.locator('textarea').fill(handoff)
  await button(review, '核对来源').click()
  await review.locator('.reuse-credits').waitFor()
  const links = await review.locator('.reuse-credits a').evaluateAll(nodes => nodes.map(node => node.href))
  assert.deepEqual(links.map(href => new URL(href).searchParams.get('version')), [source.versionId, method.versionId])
  assert.equal(new URL(links[0]).searchParams.get('example'), '2')
  await checkView(next, 'return')
  await button(review, '复制回流指令').click()
  await review.getByText(/回流指令已复制/).waitFor()
  const returned = copied
  assert.ok(!returned.includes(note))
  assert.deepEqual(payload(returned), { reuse: pin })
  assert.equal(counts.unexpectedWrites, 0)

  step = 'private-draft'
  // Model the separate authorized upload explicitly through HTTP using the copied pin.
  const draft = await create(maker.write, label + '散步邀请', payload(returned), false)
  const recipe = await (await maker.ctx.request.get(draft.target + '/recipe')).json()
  assert.deepEqual(recipe.sources.map(s => [s.kind, s.versionId, s.exampleNumber]), expected)
  assert.equal((await owner.ctx.request.get(draft.target + '/recipe')).status(), 404)
  const original = await (await owner.ctx.request.get(source.target + '/recipe')).json()
  assert.ok(!original.examples.some(item => item.versionId === draft.versionId))
  step = 'lost-source'
  await owner.write('PATCH', method.path, { allowDownload: false })
  copied = ''
  await button(review, '复制回流指令').click()
  await review.getByRole('alert').waitFor()
  assert.equal(await button(review, '复制回流指令').count(), 0)
  assert.equal(copied, '')
  assert.equal(counts.leaks, 0)
  assert.ok(counts.previews >= 6)
  assert.equal(counts.unexpectedWrites, 0)
  assert.equal(counts.pageErrors, 0)
  assert.equal(counts.consoleErrors, 0)
  await Promise.all([owner.ctx.close(), maker.ctx.close()])
  return { ...viewport, publicDiscovery: true, searchAndBack: true, pinnedResult: true, plan: true, draft: true, clipboardCapture: true,
    freshSession: true, creditPreview: true, privateDraft: true, sourceRevoked: true, ...counts }
}

async function run() {
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
  assert.match(instance, /^yaji-p4-rc9web-[a-f0-9]+$/)
  assert.ok(password)
  const browser = await chromium.launch({ channel: 'chrome', headless: true, env: { HOME: process.env.HOME, PATH: process.env.PATH } })
  try {
    const desktop = await exercise(browser, { width: 1280, height: 900 })
    const mobile = await exercise(browser, { width: 390, height: 844 })
    console.log(JSON.stringify({ desktop, mobile }))
  } finally { await browser.close() }
}

run().catch(error => {
  console.error(step, error.name, error.stack?.match(/rc9-web.cjs:\d+/)?.[0] ?? 'browser')
  process.exitCode = 1
})
