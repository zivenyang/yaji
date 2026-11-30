import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  agentKitHref, claudeCommands, claudeMcpConfig, codexCommands, codexMcpConfig,
  llmAliasHref, llmsHref, mcpEndpoint, normalizeOrigin, oauthResourceMetadata,
} from '../src/lib/agent-connect.ts'

const publicFile = (name: string) => readFileSync(new URL(`../public/${name}`, import.meta.url), 'utf8')

test('connection helpers use the current origin and do not embed credentials', () => {
  assert.equal(normalizeOrigin('https://yaji.example/'), 'https://yaji.example')
  assert.equal(mcpEndpoint('https://yaji.example/'), 'https://yaji.example/mcp')
  assert.equal(oauthResourceMetadata('http://localhost:18080/'), 'http://localhost:18080/.well-known/oauth-protected-resource')
  assert.match(claudeCommands('https://yaji.example'), /claude mcp add --transport http/)
  assert.match(claudeCommands('https://yaji.example'), /https:\/\/yaji\.example\/mcp/)
  assert.match(claudeMcpConfig('https://yaji.example'), /"type": "http"/)
  assert.match(codexCommands('https://yaji.example'), /codex mcp add yaji --url https:\/\/yaji\.example\/mcp/)
  assert.match(codexMcpConfig('https://yaji.example'), /^\[mcp_servers\.yaji\]/m)
  assert.equal(agentKitHref(), '/agent-kit/yaji-agent-kit.zip')
  assert.equal(llmsHref(), '/llms.txt')
  assert.equal(llmAliasHref(), '/llm.txt')
  for (const text of [claudeMcpConfig('https://yaji.example'), codexMcpConfig('https://yaji.example')]) {
    assert.doesNotMatch(text, /authorization|bearer|token|api[_-]?key/i)
  }
})

test('llms.txt and llm.txt guide agents to the MCP endpoint and connection kit', () => {
  const llms = publicFile('llms.txt')
  const alias = publicFile('llm.txt')
  assert.equal(llms, alias)
  for (const expected of ['# 雅集（Yaji）', '/mcp', 'claude mcp add --transport http', 'codex mcp add yaji', '/agent-kit/yaji-agent-kit.zip', '/.well-known/oauth-protected-resource', 'yaji_whoami', 'yaji_submit_feedback']) {
    assert.ok(llms.includes(expected), `llms.txt must mention ${expected}`)
  }
  const kit = readFileSync(new URL('../public/agent-kit/yaji-agent-kit.zip', import.meta.url))
  assert.ok(kit.length > 1000, 'agent kit zip must be present')
  assert.equal(kit.subarray(0, 2).toString(), 'PK', 'agent kit must be a zip archive')
  const readme = publicFile('agent-kit/README.md')
  assert.match(readme, /不是雅集 CLI/)
  assert.match(readme, /<YAJI_ORIGIN>/)
  assert.match(readme, /claude mcp add/)
  assert.match(readme, /codex mcp add/)
})
