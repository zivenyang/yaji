// Test-only backend client. The credential arrives on a private stdin pipe.
const { Client } = require('@modelcontextprotocol/sdk/client/index.js')
const { StreamableHTTPClientTransport } = require('@modelcontextprotocol/sdk/client/streamableHttp.js')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')

async function run() {
  const { resource, access_token, member_id } = JSON.parse(readFileSync(0, 'utf8'))
  assert.match(resource, /^https:\/\/127\.0\.0\.1:\d+\/mcp$/)
  const client = new Client({name:'yaji-isolated-m3',version:'1.0'})
  const transport = new StreamableHTTPClientTransport(new URL(resource), {
    requestInit: {redirect:'error',headers:{Authorization:'Bearer '+access_token}},
  })
  try {
    await client.connect(transport)
    await client.ping()
    const list = await client.listTools()
    assert.deepEqual(list.tools.map(t => t.name).sort(), ['yaji_list_my_works','yaji_whoami'])
    const me = await client.callTool({name:'yaji_whoami',arguments:{}})
    assert.equal(me.structuredContent.object.user.id, member_id)
    const page = await client.callTool({name:'yaji_list_my_works',arguments:{limit:50}})
    assert.deepEqual(page.structuredContent.object.items, [])
  } finally {
    await client.close()
  }
}
run().catch(() => { console.error('M3 MCP SDK check failed'); process.exitCode=1 })
