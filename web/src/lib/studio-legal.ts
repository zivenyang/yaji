import type { LegalDetection } from './api-types.ts'
import { chooseLegalDetection } from './legal-display.ts'

export type LegalReadyCandidate = { id: string; semver: string; status: string; legalDetection?: LegalDetection | null }

/** 法务卡目标：显式选中且仍为 ready 的版本优先，否则取第一个 ready。 */
export function selectLegalTargetId(readyIds: string[], requested: string | null): string | null {
  if (requested && readyIds.includes(requested)) return requested
  return readyIds[0] ?? null
}

/** 版本列表里选中的 ready 版本；临时上传只允许匹配同一 id。 */
export function legalTargetVersion<T extends { id: string }>(versions: T[], targetId: string | null, upload: T | null | undefined): T | null {
  if (!targetId) return null
  return versions.find(version => version.id === targetId) ?? (upload?.id === targetId ? upload : null)
}

/**
 * 只取目标版本自己的检测结果：
 * - 上传响应的 legalDetection 只在 id 完全匹配时可用；
 * - 版本详情仍是首选（刷新后完整候选）。
 */
export function legalDetectionForTarget(
  targetId: string | null,
  upload: Pick<LegalReadyCandidate, 'id' | 'legalDetection'> | null | undefined,
  detail: Pick<LegalReadyCandidate, 'id' | 'legalDetection'> | null | undefined,
): LegalDetection | null {
  if (!targetId) return null
  const uploadDetection = upload?.id === targetId ? upload.legalDetection : null
  const detailDetection = detail?.id === targetId ? detail.legalDetection : null
  return chooseLegalDetection(uploadDetection, detailDetection)
}
