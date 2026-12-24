// Isolated loopback browser, callbacks and secrets remain inside this process.
const { chromium } = require('playwright-core')
const { Client } = require('@modelcontextprotocol/sdk/client/index.js')
const { StreamableHTTPClientTransport } = require('@modelcontextprotocol/sdk/client/streamableHttp.js')
const assert = require('node:assert/strict')
const crypto = require('node:crypto')
const { readFileSync } = require('node:fs')
const { origin, pin, password, provider } = JSON.parse(readFileSync(0,'utf8'))
let stage = 'launch'
async function run() {
  assert.match(origin, /^https:\/\/127\.0\.0\.1:\d+$/)
  const browser = await chromium.launch({ channel: 'chrome', args: ['--ignore-certificate-errors-spki-list=' + pin] })
  try {
    for (const decision of ['deny', 'approve']) {
      const ctx = await browser.newContext({ locale: 'zh-CN', baseURL: origin })
      const page = await ctx.newPage()
      page.setDefaultTimeout(9000)
      const redirect = 'http://127.0.0.1:53682/consent'
      await page.route(redirect + '**', route => route.fulfill({ body: 'done' }))
      stage = 'register'
      const reg = await ctx.request.post('/oauth/register', { data: {client_name:'test-local',redirect_uris:[redirect],scope:'yaji:read'} })
      const {client_id} = await reg.json()
      const verifier = crypto.randomBytes(36).toString('base64url')
      const resource = origin + '/mcp'
      const state = crypto.randomUUID()
      const params = new URLSearchParams({client_id, resource, response_type:'code',state,scope:'yaji:read',redirect_uri:redirect,code_challenge_method:'S256',code_challenge:crypto.createHash('sha256').update(verifier).digest('base64url')})
      stage = 'login'
      await page.goto('/oauth/authorize?' + params)
      const dialog = page.getByRole('dialog')
      if (provider) await dialog.getByRole('button',{name:provider}).click()
      else {
        await dialog.locator('[name=username]').fill('browser')
        await dialog.locator('[name=password]').fill(password)
        await dialog.locator('button[type=submit]').click()
      }
      stage = decision
      await page.locator('button[value='+decision+']').click()
      await page.waitForURL(redirect+'**')
      const cb = new URL(page.url()).searchParams
      assert.equal(cb.get('state'),state)
      if (decision==='deny') {
        assert.equal(cb.get('error'),'access_denied')
        assert(!cb.has('code'))
      } else {
        stage = 'exchange'
        const exchange = async form => (await ctx.request.post('/oauth/token',{form:{client_id,resource,...form}})).json()
        const grant = await exchange({grant_type:'authorization_code',code:cb.get('code'),code_verifier:verifier,redirect_uri:redirect})
        assert(grant.refresh_token)
        const fresh = await exchange({grant_type:'refresh_token',refresh_token:grant.refresh_token})
        assert(fresh.access_token)
        stage = 'sdk'
        const client = new Client({name:'test-m35',version:'1'})
        const transport = new StreamableHTTPClientTransport(new URL(resource),{requestInit:{headers:{Authorization:'Bearer '+fresh.access_token}}})
        try {
          await client.connect(transport)
          const me = await client.callTool({name:'yaji_whoami',arguments:{}})
          assert(me.structuredContent.object.user.id)
        } finally { await client.close() }
        await ctx.request.post('/oauth/revoke',{form:{client_id,token:fresh.refresh_token}})
      }
      await ctx.close()
    }
  } finally { await browser.close() }
}
run().catch(() => { console.error(stage);process.exitCode=1 })
