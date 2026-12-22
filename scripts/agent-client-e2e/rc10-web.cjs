// Run from TestPlatformBrowser on a fresh isolated stack.
const assert = require('node:assert/strict')
const { chromium } = require('playwright-core')
const { contextFor, checkView } = require('./web-fixture.cjs')
const { GA_BASE_URL: origin, GA_INSTANCE_ID: instance } = process.env
const button = (root, name) => root.getByRole('button', { name, exact: true })
let step = 'isolation'

async function publish(write, path, semver, text, terms) {
  const { buildStoreZip } = await import('../../web/src/lib/zip-store.ts')
  const entries = [{ path: 'weekly.md', data: Buffer.from('# 周报\n\n' + text) }]
  if (terms) entries.push({ path: 'terms.md', data: Buffer.from(terms) })
  const { version } = await write('POST', path + '/versions', undefined, {
    semver, notes: text, requirements: JSON.stringify(semver === '1.0.0' ? [] : ['Markdown']),
    artifact: { name: 'weekly.zip', mimeType: 'application/zip', buffer: Buffer.from(await buildStoreZip(entries)) },
  })
  const pin = path + '/versions/' + version.id
  const legal = await write('PATCH', pin, {
    license: { kind: 'custom', name: '使用约定', file: 'terms.md' }, copyright: { holder: '隔离验收', years: '2026', notice: '© 2026 隔离验收' },
  })
  if (legal.version.licenseConfirmationRequired) await write('POST', pin + '/license-confirmation', { reason: '虚构周报测试' })
  assert.equal((await write('POST', pin + '/publish', {})).version.status, 'published')
  return version.id
}

async function exercise(browser, viewport) {
  step = 'fixture'
  const { ctx, write } = await contextFor(browser, viewport, 'linjian')
  const title = viewport.width > 500 ? '团队周报模板' : '小组周报模板'
  const { id } = await write('POST', '/api/works', { title, kind: 'doc', summary: '整理进展、负责人和下一步。' })
  const path = '/api/works/' + id
  const base = await publish(write, path, '1.0.0', '按项目整理本周进展。', '允许团队共享。')
  await write('PATCH', path, { visibility: 'public' })
  const { issue } = await write('POST', path + '/issues', { title: '模板缺少负责人', body: '请加上负责人列。', visibility: 'public', versionContextId: base })
  const target = await publish(write, path, '1.2.0', '新增负责人列，支持 Markdown 导出。', '仅限个人使用。')
  const check = (task, verificationKind, outcome, extra) => write('POST', path + '/versions/' + target + '/evidence', {
    task, verificationKind, outcome, method: 'automated', harness: '本地工作台', environment: 'macOS', ...extra,
  })
  await check('模板中已包含负责人列。', 'file_check', 'passed')
  await check('单项目用例保留了负责人。', 'isolated_run', 'passed')
  await check('合并多个项目后，输出缺少负责人。', 'isolated_run', 'failed')
  await check('仅问题验证的备注', 'file_check', 'passed', { number: issue.number })
  await write('PATCH', path + '/issues/' + issue.number, { state: 'closed', stateReason: 'completed', fixedVersionId: target })
  const guest = await contextFor(browser, viewport)
  const page = await guest.ctx.newPage()
  const counts = { pageErrors: 0, consoleErrors: 0, writes: 0, requests: 0 }
  page.on('pageerror', () => counts.pageErrors++)
  page.on('console', message => {
    if (!['warning','error'].includes(message.type())) return
    if (step === 'withdrawn' && message.text().includes('404')) return
    if (step === 'missing-license' && message.text().includes('409')) return
    counts.consoleErrors++
  })
  page.on('request', request => {
    if (request.method() !== 'GET') counts.writes++
    if (new URL(request.url()).pathname.endsWith('/quality')) counts.requests++
  })
  step = 'open'
  await page.goto('/works/' + id + '?version=' + target)
  await page.getByRole('heading', { name: title, exact: true }).first().waitFor()
  assert.equal(new URL(page.url()).searchParams.get('version'), target)
  await checkView(page, 'entry')
  assert.equal(counts.requests, 0)
  const dialog = page.getByRole('dialog')
  const open = () => page.getByRole('button', { name: /^版本与验证/ }).click()
  const select = dialog.getByLabel('选择对比基准')
  const failed = dialog.getByText('最近未通过', { exact: true })
  await open()
  await failed.waitFor()
  assert.equal(await dialog.getByText('最近通过', { exact: true }).count(), 1)
  await dialog.getByText('本类累计通过 1 次，未通过 1 次').waitFor()
  await dialog.getByText('作者验证 · 文件检查 · 通过').waitFor()
  assert.equal(await dialog.getByText('仅问题验证的备注').count(), 0)
  await checkView(page, 'overview')
  step = 'compare'
  await select.selectOption(base)
  await dialog.getByText('运行要求变化').waitFor()
  await dialog.getByText('许可声明变化').waitFor()
  await dialog.locator('summary').filter({ hasText: '修改' }).click()
  await dialog.getByText('weekly.md', { exact: true }).waitFor()
  await dialog.getByText('terms.md', { exact: true }).waitFor()
  await checkView(page, 'comparison')
  await dialog.getByText('查看文件、许可和完整验证记录').scrollIntoViewIfNeeded()
  await checkView(page, 'maintenance')
  step = 'history'
  await check('补录实际环境用例。', 'real_environment', 'passed')
  await button(dialog, '查看文件、许可和完整验证记录').click()
  const history = dialog.locator('#work-versions[open]')
  await history.getByText('补录实际环境用例。').waitFor()
  await history.getByText('单项目用例保留了负责人。').waitFor()
  await history.getByText('合并多个项目后，输出缺少负责人。').waitFor()
  assert.equal(await history.getByText('仅问题验证的备注').count(), 0)
  await dialog.getByRole('link', { name: '下载整包' }).waitFor()
  step = 'switch'
  await page.keyboard.press('Escape')
  await page.getByRole('combobox', { name: '选择作品版本' }).click()
  await page.getByRole('option', { name: /1\.0\.0/ }).click()
  await page.waitForURL(url => url.searchParams.get('version') === base)
  await open()
  await dialog.getByText('本版暂无作者自测记录。').waitFor()
  assert.equal(await failed.count(), 0)
  await button(dialog, '1.2.0').click()
  await page.waitForURL(url => url.searchParams.get('version') === target)
  await open()
  await failed.waitFor()
  await select.waitFor()
  step = 'withdrawn'
  await write('POST', path + '/versions/' + base + '/withdraw', { reason: '撤回对比基准' })
  const response = page.waitForResponse(r => r.url().endsWith('/quality?fromVersionId=' + base))
  await select.selectOption(base)
  assert.equal((await response).status(), 404)
  await dialog.getByRole('alert').waitFor()
  assert.equal(await dialog.getByText('weekly.md', { exact: true }).count(), 0)
  await button(dialog, '只看当前版').click()
  await failed.waitFor()
  step = 'release-refresh'
  await page.keyboard.press('Escape')
  const latest = await publish(write, path, '2.0.0', '重新整理项目和负责人。', '仅限个人使用。')
  await open()
  await button(dialog, '2.0.0').waitFor()
  await select.waitFor()
  assert.deepEqual(await select.locator('option').allTextContents(), ['选择对比基准', '2.0.0'])
  await select.selectOption(latest)
  await dialog.getByText(/许可、版权、运行要求.*均未变化/).waitFor()
  await checkView(page, 'baselines')
  step = 'distribution-refresh'
  await write('PATCH', path, { allowDownload: false })
  const lateFailure = '实际环境缺少负责人，已补录。'
  await check(lateFailure, 'real_environment', 'failed')
  await button(dialog, '查看文件、许可和完整验证记录').click()
  await history.getByText(lateFailure).waitFor()
  const snapshots = history.locator('li').filter({ hasText: '2.0.0 · ' })
  await snapshots.getByText('默认安装').waitFor()
  await snapshots.getByText('最新版本').waitFor()
  assert.equal(await history.getByText('默认安装').count(), 1)
  assert.equal(await history.getByText('最新版本').count(), 1)
  assert.equal(await history.getByText(/1\.0\.0 · /).count(), 0)
  assert.equal(await dialog.locator('a[download]').count(), 0)
  await snapshots.scrollIntoViewIfNeeded()
  await checkView(page, 'distribution')
  step = 'selector-refresh'
  await page.keyboard.press('Escape')
  await page.getByRole('combobox', { name: '选择作品版本' }).click()
  await page.getByRole('option', { name: /2\.0\.0.*默认/ }).waitFor()
  assert.equal(await page.getByRole('option', { name: /1\.2\.0.*默认/ }).count(), 0)
  await page.keyboard.press('Escape')
  step = 'technical-history'
  await button(page, '文件与使用条件').click()
  const summary = dialog.locator('#work-versions summary')
  await summary.waitFor()
  const newer = '打开技术详情后新增的记录。'
  await check(newer, 'file_check', 'failed')
  await summary.click()
  await history.getByText(lateFailure).waitFor()
  await history.getByText(newer).waitFor()
  assert.equal(await history.getByText('尚无版本验证记录').count(), 0)
  assert.equal(await dialog.locator('a[download]').count(), 0)
  await history.getByText(newer).scrollIntoViewIfNeeded()
  await checkView(page, 'technical-history')
  step = 'unavailable-history'
  await page.keyboard.press('Escape')
  await open()
  await dialog.getByText(newer).waitFor()
  // Model a partial work response, then restore the real fixed version on retry.
  await page.route(url => url.pathname === path && url.searchParams.get('version') === target, async route => {
    const response = await route.fetch({ maxRedirects: 0 })
    const data = await response.json()
    data.version.evidenceUnavailable = true
    data.version.evidence = []
    await route.fulfill({ response, json: data })
  }, { times: 1 })
  await button(dialog, '查看文件、许可和完整验证记录').click()
  await history.getByRole('alert').getByText(/暂时无法读取本版验证记录/).waitFor()
  assert.equal(await history.getByText(/尚无.*验证记录/).count(), 0)
  await history.getByRole('alert').scrollIntoViewIfNeeded()
  await checkView(page, 'unavailable')
  await button(history, '重试').click()
  await history.getByText(newer).waitFor()
  assert.equal(await history.getByRole('alert').count(), 0)
  step = 'missing-license'
  await page.keyboard.press('Escape')
  const missing = await publish(write, path, '2.0.1', '当前版本缺少许可文件。')
  await open()
  await select.selectOption(missing)
  await dialog.getByRole('alert').getByText(/无法核对许可变化/).waitFor()
  await checkView(page, 'missing-license')
  await button(dialog, '只看当前版').click()
  await dialog.getByText(newer).waitFor()
  step = 'archive'
  await page.keyboard.press('Escape')
  await write('POST', path + '/archive', {})
  await page.reload()
  await open()
  await dialog.getByText(/停止发版和新增反馈/).waitFor()
  await dialog.getByText(/公开问题只读/).waitFor()
  await checkView(page, 'archived')
  await ctx.close()
  await guest.ctx.close()
  assert.equal(counts.writes, 0)
  assert.equal(counts.pageErrors, 0)
  assert.equal(counts.consoleErrors, 0)
  return { ...viewport, compare: true, checks: true, history: true, licenseFile: true, missingLicense: true, refreshedVersions: true, downloadDisabled: true, bothHistories: true, evidenceRetry: true, issueScope: true, switched: true, withdrawn: true, archived: true, ...counts }
}

async function run() {
  assert.match(origin, /^https:\/\/127\.0\.0\.1:\d+$/)
  assert.match(instance, /^yaji-(?:p4-rc10web|m2-browser)-[a-f0-9]+$/)
  assert.ok(process.env.YAJI_TEST_ISSUER)
  const browser = await chromium.launch({ channel: 'chrome', args: ['--ignore-certificate-errors-spki-list=' + process.env.YAJI_TEST_SPKI], headless: true, env: { HOME: process.env.HOME, PATH: process.env.PATH } })
  try {
    const desktop = await exercise(browser, { width: 1280, height: 900 })
    const mobile = await exercise(browser, { width: 390, height: 844 })
    console.log(JSON.stringify({ desktop, mobile }))
  } finally { await browser.close() }
}
run().catch(error => {
  console.error(step, error.name, error.stack?.match(/rc10-web.cjs:\d+/)?.[0] ?? 'browser')
  process.exitCode = 1
})
