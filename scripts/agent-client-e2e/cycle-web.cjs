// Playwright uses separate fresh contexts for the author and the reviewer.
// Only the disposable instance's login form and session endpoints see credentials.
const assert = require('node:assert/strict')
const fs = require('node:fs')
const { chromium } = require('playwright-core')
const { origin, password, title, instance } = JSON.parse(fs.readFileSync(0, 'utf8'))
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
assert.match(instance, /^yaji-p4-intentcycle-[a-f0-9]+$/)

async function run() {
  const browser = await chromium.launch({ channel: 'chrome', headless: true })
  try {
    const login = async (username, path) => {
      const ctx = await browser.newContext({ locale: 'zh-CN', baseURL: origin })
      ctx.setDefaultTimeout(14000)
      await ctx.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
      const session = await (await ctx.request.get('/api/auth/session')).json()
      assert.equal(session.instance.id, instance)
      assert.equal(session.instance.publishReview, 'manual')
      const res = await ctx.request.post('/api/auth/login', { data: { username, password } })
      assert.equal(res.status(), 200)
      const page = await ctx.newPage()
      await page.goto(path)
      return page
    }
    const owner = await login('linjian', '/studio')
    const button = (root, name) => root.getByRole('button', {name, exact: true})
    await button(owner, '更多作品操作 · ' + title).click()
    const expected = owner.waitForResponse(res => res.url().includes('/action-preview?action=share'))
    await button(owner, '核对发布影响').click()
    const preview = await (await expected).json()
    assert.equal(preview.workTitle, title)
    assert.equal(preview.allowed, true)
    assert.equal(preview.current.visibility, 'private')
    assert.equal(preview.effect, 'pending_approval')
    assert.deepEqual(preview.ifApplied.publicVersionIds, [preview.versionId])
    assert.equal(preview.ifApplied.defaultVersionId, preview.versionId)
    await owner.getByText('提交后仍为私有。独立审批通过后，整件作品才会公开。').waitFor()
    const workPath = '/api/works/' + preview.workId
    const applied = owner.waitForResponse(res => res.url() === origin + workPath && res.request().method() === 'PATCH')
    await button(owner, '提交公开申请').click()
    const response = await applied
    assert.equal(response.status(), 202)
    const request = response.request()
    assert.equal(request.postDataJSON().expectedSnapshot, preview.snapshot)
    assert.equal(request.headers()['x-yaji-require-snapshot'], '1')
    const pending = await response.json()
    assert.equal(pending.outcome.kind, 'pending_approval')
    assert.ok(pending.approvalId)
    await owner.getByText('《' + title + '》的公开申请已提交，审批前保持私有。').waitFor()
    const fixedUrl = origin + workPath + '?version=' + preview.versionId
    assert.equal((await fetch(fixedUrl)).status, 404)
    const admin = await login('admin', '/admin/approvals')
    const item = admin.locator('[data-slot="card"]').filter({hasText: pending.approvalId}).filter({hasText: preview.workId}).last()
    await button(item, '批准并执行').click()
    const dialog = admin.getByRole('alertdialog')
    await dialog.getByRole('textbox').fill('核对虚构周报固定版与测试范围，仅限隔离实例')
    const decision = admin.waitForResponse(res => res.url().endsWith('/' + pending.approvalId + '/approve'))
    await button(dialog, '批准并执行').click()
    assert.equal((await decision).status(), 200)
    const visible = await (await fetch(fixedUrl)).json()
    assert.equal(visible.work.visibility, 'public')
    assert.equal(visible.version.id, preview.versionId)
    assert.equal(visible.version.digest, preview.digest)
    console.log(JSON.stringify({ preview: true, snapshotChecked: true, pending: 202, anonymousBefore: 404, separateReviewer: true, fixedVersionVisible: true }))
  } finally { await browser.close() }
}

run().catch(error => {
  // Report only the check location. Traces, response bodies and cookies stay out of reports.
  console.error(error.name, error.stack?.match(/cycle-web.cjs:\d+/)?.[0] ?? 'browser')
  process.exitCode = 1
})
