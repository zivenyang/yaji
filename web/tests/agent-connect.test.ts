import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  agentKitHref, claudeCommands, claudeMcpConfig, codexLoginCommand, codexMcpConfig,
  llmsHref, mcpEndpoint, normalizeOrigin, oauthResourceMetadata,
} from '../src/lib/agent-connect.ts'
import { mapIssueDetail, mapNotificationList, mapWorkTopicDetail } from '../src/lib/api-mapping.ts'

const publicFile = (name: string) => readFileSync(new URL(`../public/${name}`, import.meta.url), 'utf8')

test('connection helpers use the current origin and do not embed credentials', () => {
  assert.equal(normalizeOrigin('https://yaji.example/'), 'https://yaji.example')
  assert.equal(mcpEndpoint('https://yaji.example/'), 'https://yaji.example/mcp')
  assert.equal(oauthResourceMetadata('http://localhost:18080/'), 'http://localhost:18080/.well-known/oauth-protected-resource/mcp')
  assert.match(claudeCommands('https://yaji.example'), /claude mcp add --transport http/)
  assert.match(claudeCommands('https://yaji.example'), /https:\/\/yaji\.example\/mcp/)
  assert.match(claudeMcpConfig('https://yaji.example'), /"type": "http"/)
  assert.match(codexLoginCommand('full'), /codex mcp login yaji --oauth-client-registration dcr --scopes/)
  assert.match(codexMcpConfig('https://yaji.example'), /^\[mcp_servers\.yaji\]/m)
  assert.equal(agentKitHref(), '/agent-kit/yaji-agent-kit.zip')
  assert.equal(llmsHref(), '/llms.txt')
  for (const text of [claudeMcpConfig('https://yaji.example'), codexMcpConfig('https://yaji.example')]) {
    assert.doesNotMatch(text, /authorization|bearer|token|api[_-]?key/i)
  }
})

test('llms.txt guides agents to the MCP endpoint and connection kit', () => {
  const llms = publicFile('llms.txt')
  for (const expected of ['# 雅集（Yaji）', '/mcp', 'claude mcp add --transport http', 'codex mcp add yaji', '/agent-kit/yaji-agent-kit.zip', '/.well-known/oauth-protected-resource', 'yaji_whoami', 'yaji_get_guide', 'yaji_get_task', 'yaji_create_issue', 'yaji_submit_report', 'yaji_list_notifications', 'yaji_manage_issue', 'yaji_list_work_topics', 'yaji_reply_to_topic', 'Topic↔Issue']) {
    assert.ok(llms.includes(expected), `llms.txt must mention ${expected}`)
  }
  assert.equal(llms, publicFile('agent-kit/llms.txt'))
  const skill = publicFile('agent-kit/yaji/SKILL.md')
  assert.match(skill, /yaji_get_guide/)
  assert.match(skill, /只有用户明确要求或授权时/)
  const kit = readFileSync(new URL('../public/agent-kit/yaji-agent-kit.zip', import.meta.url))
  assert.ok(kit.length > 1000, 'agent kit zip must be present')
  assert.equal(kit.subarray(0, 2).toString(), 'PK', 'agent kit must be a zip archive')
  const readme = publicFile('agent-kit/README.md')
  assert.match(readme, /已有的 Agent/)
  assert.match(readme, /<YAJI_ORIGIN>/)
  assert.match(readme, /claude mcp add/)
  assert.match(readme, /codex mcp add/)
  const { toolSchemaVersion } = JSON.parse(publicFile('agent-kit/contract-examples.json'))
  assert.ok(skill.includes(`tool-schema-version: "${toolSchemaVersion}"`))
  for (const source of [llms, skill, readme]) {
    for (const token of ['Topic↔Issue', 'yaji_manage_topic_issue', 'confirmed=true', 'yaji_get_notification_preferences', 'yaji_set_notification_preferences']) {
      assert.ok(source.includes(token), token)
    }
  }
})

test('topic samples preserve the reviewed public target, fix version and existing notification mutes', () => {
  const { examples } = JSON.parse(publicFile('agent-kit/contract-examples.json'))
  const topic = mapWorkTopicDetail(examples.topicFollowUp.structuredContent.object)
  const { issue, sourceTopics, fix } = mapIssueDetail(examples.issueFix.structuredContent.object)
  assert.equal(topic.canManageIssues, true)
  assert.equal(issue.visibility, 'public')
  assert.equal(topic.topic.workId, issue.workId)
  assert.deepEqual(sourceTopics, [{ id: topic.topic.id }])
  assert.deepEqual(examples.resolve.structuredContent.object.sourceTopics, sourceTopics)
  assert.ok(fix && fix.versionId === issue.fixedVersionId && fix.notes)
  assert.equal(issue.authorVerification?.versionId, fix.versionId)
  assert.equal(topic.linkedIssues[0].fixedVersionId, fix.versionId)
  assert.equal(topic.linkedIssues[0].id, issue.id)

  const { topicIssueCreate, topicIssueLink, topicIssueUnlink } = examples
  assert.deepEqual(topicIssueCreate.additionalScopes, ['yaji:feedback'])
  const keys = new Set<string>()
  for (const [action, sample] of [['create', topicIssueCreate], ['link', topicIssueLink], ['unlink', topicIssueUnlink]]) {
    const { arguments: args, structuredContent: { object: receipt } } = sample
    assert.equal(sample.name, 'yaji_manage_topic_issue')
    assert.equal(sample.scope, 'yaji:publish')
    assert.equal(args.confirmed, true)
    assert.equal(args.action, action)
    assert.ok(args.idempotency_key.length >= 8 && args.idempotency_key.length <= 128)
    keys.add(args.idempotency_key)
    assert.equal(receipt.topicId, args.topicId)
    assert.equal(receipt.workId, issue.workId)
    assert.equal(receipt.issueId, issue.id)
    assert.equal(receipt.number, issue.number)
    if (action === 'create') {
      assert.equal(args.topicId, topic.topic.id)
      assert.equal(args.title, issue.title)
      assert.equal(args.versionContextId, issue.versionContextId)
    } else {
      assert.equal(args.issueId, issue.id)
      assert.equal(args.number, issue.number)
    }
  }
  assert.equal(keys.size, 3)

  const inbox = mapNotificationList(examples.discussionNotifications.structuredContent.object)
  assert.deepEqual(inbox.items.map(item => item.type), ['topic_resolved', 'topic_reply'])
  assert.ok(inbox.items.every(item => item.payload.topicId === topic.topic.id && item.workId === issue.workId))
  assert.equal(inbox.items[0].issueId, issue.id)
  assert.equal(inbox.items[0].payload.versionId, fix.versionId)
  const { notificationPreferences: before, setNotificationPreferences: after } = examples
  assert.equal(before.name, 'yaji_get_notification_preferences')
  assert.equal(after.name, 'yaji_set_notification_preferences')
  assert.deepEqual(after.arguments.muted, [...before.structuredContent.object.muted, 'topic_reply', 'topic_resolved'])
  assert.deepEqual(after.structuredContent.object.muted, after.arguments.muted)
})

test('tool profiles change the discovery header without changing the OAuth resource', () => {
  const origin = 'https://yaji.example'
  assert.equal(claudeMcpConfig(origin), claudeMcpConfig(origin, 'use'))
  assert.equal(claudeCommands(origin), claudeCommands(origin, 'use'))
  assert.equal(codexMcpConfig(origin), codexMcpConfig(origin, 'use'))
  assert.deepEqual(JSON.parse(publicFile('agent-kit/claude-code.mcp.json')), JSON.parse(claudeMcpConfig('<YAJI_ORIGIN>', 'use')))
  assert.ok(publicFile('agent-kit/codex.config.toml').includes(codexMcpConfig('<YAJI_ORIGIN>', 'use')))
  assert.ok(publicFile('agent-kit/README.md').includes(codexLoginCommand('use')))
  for (const mode of ['use', 'publish', 'maintain', 'full'] as const) {
    const cc = JSON.parse(claudeMcpConfig(origin, mode)).mcpServers.yaji
    assert.equal(cc.url, origin + '/mcp')
    assert.equal(cc.headers['X-Yaji-Profile'], mode)
    const strict = mode === 'publish' || mode === 'maintain'
    assert.equal(cc.headers['X-Yaji-Require-Snapshot'], strict ? '1' : undefined)
    assert.equal(claudeCommands(origin, mode).includes('--header "X-Yaji-Require-Snapshot: 1"'), strict)
    assert.equal(codexMcpConfig(origin, mode).includes('"X-Yaji-Require-Snapshot" = "1"'), strict)
    assert.ok(codexMcpConfig(origin, mode).includes(`"X-Yaji-Profile" = "${mode}"`))
  }
  assert.doesNotMatch(codexLoginCommand('use'), /publish|feedback/)
})
