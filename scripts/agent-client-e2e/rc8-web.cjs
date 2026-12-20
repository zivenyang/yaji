// Run from the repo root after building web/dist, with playwright-core and Chrome:
// bash scripts/ga-isolated-stack.sh run --role rc8web -- node scripts/agent-client-e2e/rc8-web.cjs
const assert = require('node:assert/strict')
const { randomUUID } = require('node:crypto')
const { chromium } = require('playwright-core')
const { GA_BASE_URL: origin, GA_INSTANCE_ID: instance, GA_DEV_PASSWORD: password } = process.env
const button = (root, name) => root.getByRole('button', { name, exact: true })
const link = (root, name) => root.getByRole('link', { name, exact: true })
let step = 'isolation'

async function login(browser, viewport, username) {
  const context = await browser.newContext({ locale: 'zh-CN', viewport, baseURL: origin, serviceWorkers: 'block' })
  context.setDefaultTimeout(12000)
  await context.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  const session = await (await context.request.get('/api/auth/session', { maxRedirects: 0 })).json()
  assert.equal(session.instance.id, instance)
  assert.equal(session.instance.publishReview, 'auto')
  const res = await context.request.post('/api/auth/login', { data: { username, password }, maxRedirects: 0 })
  assert.equal(res.status(), 200)
  const { csrfToken } = await res.json()
  const page = await context.newPage()
  const write = async (method, path, data, multipart) => {
    const result = await context.request.fetch(path, {
      method, data, multipart, maxRedirects: 0, headers: { 'X-CSRF-Token': csrfToken, Origin: origin },
    })
    assert.ok(result.ok(), 'HTTP ' + result.status())
    return result.json()
  }
  return { page, write }
}

async function publish(write, path, semver, notes, content) {
  const { version } = await write('POST', path + '/versions', undefined, {
    semver, notes, artifact: { name: 'weekly.md', mimeType: 'text/markdown', buffer: Buffer.from(content) },
  })
  const target = path + '/versions/' + version.id
  const legal = await write('PATCH', target, {
    license: { kind: 'unspecified' }, copyright: { holder: '集成测试', years: '2026', notice: '© 2026 集成测试' },
  })
  if (legal.version.licenseConfirmationRequired) {
    await write('POST', target + '/license-confirmation', { reason: '隔离环境虚构周报' })
  }
  const published = await write('POST', target + '/publish', {})
  assert.equal(published.version.status, 'published')
  return version.id
}

async function clickAndRead(page, control, path, status = 201, method = 'POST') {
  const [response] = await Promise.all([
    page.waitForResponse(res => res.url() === origin + path && res.request().method() === method),
    control.click(),
  ])
  assert.equal(response.status(), status)
  return { data: await response.json(), request: response.request() }
}

async function fits(page) {
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
}

async function exercise(browser, viewport) {
  step = 'fixture'
  const { page: owner, write } = await login(browser, viewport, 'linjian')
  const { page: reader } = await login(browser, viewport, 'mingjing')
  let errors = 0
  for (const page of [owner, reader]) page.on('pageerror', () => { errors++ })
  const title = '修复验收周报 ' + randomUUID().slice(0, 8)
  const { id } = await write('POST', '/api/works', { title, kind: 'doc', summary: '虚构周报', tags: ['测试'] })
  const work = '/works/' + id
  const path = '/api' + work
  const first = await publish(write, path, '1.0.0', '周报初稿', '# 周报\n\n任务与进度')
  assert.equal((await write('PATCH', path, { visibility: 'public' })).visibility, 'public')
  const original = work + '?version=' + first
  step = 'topic'
  await reader.goto(original)
  await button(reader, '聊聊这个作品…').click()
  const topicBody = '导出的周报缺少负责人。这里还有无需引用的内容。'
  await reader.locator('#topic-new-body').fill(topicBody)
  const post = await clickAndRead(reader, button(reader, '发布话题'), path + '/topics')
  const topicId = post.data.topic.id
  const topic = '/api/topics/' + topicId
  step = 'reply'
  await owner.goto(original + '&topic=' + topicId)
  const thread = owner.locator('.topic-thread')
  await thread.locator('#topic-reply-body').fill('我会补上负责人列。')
  const reply = await clickAndRead(owner, button(thread, '回复'), topic + '/replies')
  const anchor = '#reply-' + reply.data.reply.id
  const notice = label => reader.locator('.inbox-item').filter({ hasText: title }).filter({ hasText: label })
  step = 'reply-notice'
  await reader.goto('/notifications')
  await link(notice('话题有新回复'), '查看话题').click()
  await reader.locator(anchor).getByText('我会补上负责人列。').waitFor()
  assert.equal(new URL(reader.url()).hash, anchor)
  assert.equal(new URL(reader.url()).searchParams.get('topic'), topicId)
  assert.equal(await button(reader, '跟进问题').count(), 0)
  await fits(reader)

  step = 'review'
  const dialog = owner.getByRole('dialog')
  const issueTitle = '周报导出应保留负责人'
  const issueBody = '导出的周报缺少负责人。'
  const issueAction = topic + '/issues'
  let writes = 0
  owner.on('request', req => { if (req.method() === 'POST' && req.url() === origin + issueAction) writes++ })
  await button(thread, '跟进问题').click()
  assert.equal(await dialog.locator('#follow-up-title').inputValue(), '')
  assert.equal(await dialog.locator('#follow-up-body').inputValue(), '')
  await button(dialog, '引用话题原文').click()
  assert.equal(await dialog.locator('#follow-up-body').inputValue(), topicBody)
  await dialog.locator('#follow-up-title').fill(issueTitle)
  await dialog.locator('#follow-up-body').fill(issueBody)
  const pin = dialog.getByRole('checkbox', { name: '反馈版本为 1.0.0' })
  assert.equal(await pin.isChecked(), false)
  await pin.check()
  await button(dialog, '核对内容').click()
  await dialog.getByText(issueBody, { exact: true }).waitFor()
  await fits(owner)
  assert.equal(writes, 0)
  // Let the server commit, then drop the receipt before the browser sees it.
  step = 'lost-receipt'
  let committed, originalKey
  await owner.route(origin + issueAction, async route => {
    originalKey = route.request().headers()['idempotency-key']
    const response = await route.fetch({ maxRedirects: 0 })
    if (response.status() === 201) committed = await response.json()
    await route.abort('failed')
  }, { times: 1 })
  await button(dialog, '公开创建并关联').click()
  await button(dialog, '刷新话题').waitFor()
  assert.ok(committed && originalKey)
  assert.equal(await button(dialog, '返回修改').count(), 0)
  step = 'create-retry'
  const created = await clickAndRead(owner, button(dialog, '重试'), issueAction)
  assert.equal(created.request.headers()['idempotency-key'], originalKey)
  assert.deepEqual(created.data, committed)
  assert.deepEqual(created.request.postDataJSON(), { action: 'create', confirmed: true, title: issueTitle, body: issueBody, versionContextId: first })
  const { issueId, number } = created.data
  assert.equal(number, 1)
  assert.ok(issueId)
  await write('POST', path + '/issues', { visibility: 'internal', title: '仅限内部的问题' })
  step = 'unlink'
  await button(thread, '解除问题 #1 的关联').click()
  await dialog.getByText(issueTitle).waitFor()
  assert.equal(writes, 2)
  const removed = await clickAndRead(owner, button(dialog, '解除关联'), issueAction, 200)
  assert.deepEqual(removed.request.postDataJSON(), { action: 'unlink', issueId, number, confirmed: true })
  await thread.getByText(issueTitle).waitFor({ state: 'detached' })
  step = 'link'
  await button(thread, '跟进问题').click()
  await dialog.getByRole('tab', { name: '关联已有问题' }).click()
  await dialog.getByText(issueTitle).waitFor()
  assert.equal(await dialog.getByText('仅限内部的问题').count(), 0)
  await dialog.getByText(issueTitle).click()
  assert.equal(writes, 3)
  const linked = await clickAndRead(owner, button(dialog, '确认公开关联'), issueAction, 200)
  assert.deepEqual(linked.request.postDataJSON(), { action: 'link', issueId, number, confirmed: true })
  assert.equal(writes, 4)
  const notes = '补齐周报的负责人列。'
  step = 'fixed-version'
  const fixed = await publish(write, path, '1.0.1', notes, '# 周报\n\n任务、负责人和进度')
  await thread.getByText(issueTitle).click()
  await button(owner, '关闭 Issue').click()
  await dialog.locator('#close-fixed-version').click()
  const preview = owner.waitForResponse(res => res.url().includes('/versions/' + fixed + '/action-preview?action=resolve'))
  await owner.getByRole('option', { name: /1\.0\.1/ }).click()
  const decision = await (await preview).json()
  assert.equal(decision.allowed, true)
  assert.equal(decision.issueId, issueId)
  assert.deepEqual(decision.sourceTopics, [{ id: topicId }])
  await dialog.getByText('关联的 1 个公开话题会显示修复版，发起人可能收到站内提醒。', { exact: true }).waitFor()
  assert.ok(decision.snapshot)
  step = 'close'
  const closed = await clickAndRead(owner, dialog.locator('button[type=submit]'), path + '/issues/1', 200, 'PATCH')
  assert.equal(closed.request.postDataJSON().expectedSnapshot, decision.snapshot)
  assert.equal(closed.data.issue.fixedVersionId, fixed)
  assert.equal(closed.data.issue.state, 'closed')
  step = 'resolved-notice'
  await reader.goto('/notifications')
  const resolved = notice('话题里的问题有了修复版')
  const target = work + '?version=' + fixed
  assert.equal(await link(resolved, '打开修复版 1.0.1').getAttribute('href'), target)
  await fits(reader)
  await link(resolved, '查看问题 #1 的修复说明').click()
  await reader.getByText('修复版本 1.0.1', { exact: true }).waitFor()
  await reader.getByText(notes, { exact: true }).waitFor()
  step = 'comparison'
  await button(reader, '比较文件').click()
  await reader.getByText('1.0.0 → 1.0.1').waitFor()
  await reader.getByText('修改 · 1').waitFor()
  await reader.getByText('weekly.md').waitFor()
  await fits(reader)
  step = 'source'
  await link(reader, '回到原话题').click()
  const returned = reader.locator('.topic-thread')
  await returned.getByText('#1 · 已关闭').waitFor()
  assert.equal(new URL(reader.url()).searchParams.get('topic'), topicId)
  assert.equal(await button(reader, '跟进问题').count(), 0)
  await fits(reader)
  await link(returned, '查看修复版').click()
  await reader.waitForURL(origin + target)
  await reader.getByRole('heading', { name: title, exact: true }).waitFor()

  // Topics belong to the work. An existing discussion must remain reachable
  // from both entry points when there is no longer a stable default version.
  step = 'prerelease-only'
  const prerelease = await publish(write, path, '2.0.0-rc.1', '试用新版', '# 周报试用版')
  const withdraw = version => write('POST', path + '/versions/' + version + '/withdraw', { reason: '仅保留预发布版验收回跳' })
  await withdraw(first)
  const remaining = await withdraw(fixed)
  assert.equal(remaining.defaultVersionId, null)
  assert.equal(remaining.latestVersionId, prerelease)
  step = 'prerelease-notice'
  await reader.goto('/notifications')
  await link(notice('话题有新回复'), '查看话题').click()
  await reader.getByText('尚无正式版本', { exact: true }).waitFor()
  await reader.locator(anchor).getByText('我会补上负责人列。').waitFor()
  assert.equal(new URL(reader.url()).hash, anchor)
  assert.equal(new URL(reader.url()).searchParams.get('version'), null)
  assert.equal(await link(returned, '查看修复版').count(), 0)
  step = 'prerelease-source'
  await returned.getByText(issueTitle).click()
  await reader.getByText('问题已关联修复版，当前无法查看该版本。').waitFor()
  await link(reader, '回到原话题').click()
  await returned.getByText('#1 · 已关闭').waitFor()
  assert.equal(new URL(reader.url()).searchParams.get('topic'), topicId)
  assert.equal(new URL(reader.url()).searchParams.get('version'), null)
  await fits(reader)
  step = 'withdrawn-fixed-link'
  await reader.goto(target + '&topic=' + topicId + anchor)
  await reader.getByText('找不到这个版本', { exact: true }).waitFor()
  assert.equal(new URL(reader.url()).searchParams.get('version'), fixed)
  assert.equal(await returned.count(), 0)
  assert.equal(errors, 0)
  await Promise.all([owner.context().close(), reader.context().close()])
  return {
    ...viewport, replyAnchor: true, ownerReview: true, sameKeyReplay: true, unlinkAndRelink: true,
    internalExcluded: true, snapshotChecked: true, reviewedTopicImpact: true, fixNotice: true, fileChanges: 1,
    backToTopic: true, fixedVersion: true, prereleaseReply: true, prereleaseSource: true,
    withdrawnNoFallback: true, pageErrors: errors,
  }
}

async function run() {
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
  assert.match(instance, /^yaji-p4-rc8web-[a-f0-9]+$/)
  assert.ok(password)
  const browser = await chromium.launch({ channel: 'chrome', headless: true, env: { HOME: process.env.HOME, PATH: process.env.PATH } })
  try {
    const desktop = await exercise(browser, { width: 1280, height: 900 })
    const mobile = await exercise(browser, { width: 390, height: 844 })
    console.log(JSON.stringify({ desktop, mobile }))
  } finally { await browser.close() }
}

run().catch(error => {
  // Do not dump requests, session data, or user content into the report.
  console.error(step, error.name, error.stack?.match(/rc8-web.cjs:\d+/)?.[0] ?? 'browser')
  process.exitCode = 1
})
