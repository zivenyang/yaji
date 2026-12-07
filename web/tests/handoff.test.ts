import assert from 'node:assert/strict'
import test from 'node:test'
import { handoffActionText, handoffKind, promptFileForVersion } from '../src/lib/handoff.ts'
import type { VersionView, WorkCard } from '../src/lib/api-types.ts'
import type { Translate } from '../src/lib/i18n.ts'

const translate = ((key: string) => key) as unknown as Translate
const work = { kind: 'skill', packageName: '@linjian/weekly-notes', title: '周报速写' } as WorkCard
const version = {
  id: 'ver_fixed', semver: 'v1.2.0', prerelease: false,
  files: [{ path: 'SKILL.md', size: 1, sha256: 'sha256:x', contentType: 'text/markdown' }, { path: 'prompt.md', size: 1, sha256: 'sha256:y', contentType: 'text/markdown', text: '# Prompt' }],
} as unknown as VersionView

test('handoff text locks the exact package version and harness', () => {
  assert.equal(handoffKind(work), 'skill')
  const text = handoffActionText(translate, work, version, 'https://yaji.example/works/wk_1?version=ver_fixed', 'Codex CLI')
  assert.match(text, /@linjian\/weekly-notes@1\.2\.0/)
  assert.match(text, /"versionId": "ver_fixed"/)
  assert.match(text, /"harness": "Codex CLI"/)
  assert.doesNotMatch(text, /latest|next/i)
})

test('prompt source is selected from the fixed version files', () => {
  assert.equal(promptFileForVersion(version)?.path, 'prompt.md')
  assert.equal(handoffKind({ kind: 'site' } as WorkCard), null)
})
