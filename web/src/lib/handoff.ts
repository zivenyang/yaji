import type { VersionView, WorkCard } from './api-types.ts'
import type { Translate } from './i18n.ts'
import { fixedPackageRef } from './package-ref.ts'

export type HandoffKind = 'skill' | 'plugin' | 'mcp'
export type HandoffHarness = 'Claude Code' | 'Codex CLI'

/** Skill/插件/MCP 使用同一份固定版 handoff；网页、文档不进入 Agent 安装流程。 */
export function handoffKind(work: Pick<WorkCard, 'kind'>): HandoffKind | null {
  return work.kind === 'skill' || work.kind === 'plugin' || work.kind === 'mcp' ? work.kind : null
}

export function handoffActionLabel(t: Translate, work: Pick<WorkCard, 'kind'>): string {
  const kind = handoffKind(work)
  if (kind === 'mcp') return t('detail.action.handoff.mcp')
  if (kind === 'plugin') return t('detail.action.handoff.plugin')
  return t('detail.action.handoff.skill')
}

export function handoffActionText(t: Translate, work: WorkCard, version: VersionView, fixedLink: string, harness: HandoffHarness = 'Claude Code'): string {
  const kind = handoffKind(work)
  if (!kind) return ''
  const guidance = kind === 'plugin'
    ? t('detail.acquire.guidance.plugin')
    : kind === 'mcp'
      ? t('detail.acquire.guidance.mcp')
      : t('detail.acquire.guidance.skill')
  const reference = work.packageName ? fixedPackageRef(work.packageName, version) : fixedLink
  return `${t('detail.acquire.prompt', { guidance })}\n${JSON.stringify({
    action: kind === 'mcp' ? 'connect' : kind === 'plugin' ? 'get' : 'install',
    harness, versionId: version.id, reference, link: fixedLink,
  }, null, 2)}`
}

/** A prompt work's copy source is a fixed-version prompt file, never the whole package. */
export function promptFileForVersion(version: VersionView) {
  return version.files.find(file => file.path === 'prompt.txt' || file.path === 'prompt.md' || file.path.endsWith('/prompt.txt') || file.path.endsWith('/prompt.md'))
}
