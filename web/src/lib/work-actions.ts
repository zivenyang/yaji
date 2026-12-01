import type { WorkCard, VersionSummary } from './api-types.ts'

/** 归档作品的旧反馈表单在提交时才 409；入口直接隐藏。 */
export function shouldOfferFeedback(work: Pick<WorkCard, 'state'>): boolean {
  return work.state !== 'archived'
}

/** 仅预发布默认空版页也需要作品级收藏入口（不依赖选中版本）。 */
export function shouldOfferEmptyVersionBookmark(work: Pick<WorkCard, 'defaultVersionId' | 'latestVersion'>): boolean {
  return !work.defaultVersionId && work.latestVersion?.prerelease === true
}

/** 预发布整包下载必须二次确认；正式版不增加多余打断。 */
export function requiresPrereleaseConfirmation(version: Pick<VersionSummary, 'prerelease'>): boolean {
  return version.prerelease
}
