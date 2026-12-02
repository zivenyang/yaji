import type { WorkCard, VersionSummary } from './api-types.ts'

/**
 * 举报入口（P2 §2.2）：目标作品必须公开可读；私有作品 404、禁止 break-glass，
 * 下架作品 410/404。归档作品仍允许举报，因此归档不隐藏入口。
 */
export function shouldOfferReport(work: Pick<WorkCard, 'state' | 'visibility'>): boolean {
  return work.visibility === 'public' && work.state !== 'taken_down'
}

/** Issues 入口：作品开启 Issues 且可在公开面展示（内部 Issues 对非参与者只会 404）。 */
export function showsIssuesEntry(work: Pick<WorkCard, 'issues'>): boolean {
  return work.issues.enabled
}

/** 仅预发布默认空版页也需要作品级收藏入口（不依赖选中版本）。 */
export function shouldOfferEmptyVersionBookmark(work: Pick<WorkCard, 'defaultVersionId' | 'latestVersion'>): boolean {
  return !work.defaultVersionId && work.latestVersion?.prerelease === true
}

/** 预发布整包下载必须二次确认；正式版不增加多余打断。 */
export function requiresPrereleaseConfirmation(version: Pick<VersionSummary, 'prerelease'>): boolean {
  return version.prerelease
}
