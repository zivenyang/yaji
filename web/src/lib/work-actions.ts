import type { CreationTarget } from './creation.ts'
import { handoffKind } from './handoff.ts'
import type { WorkCard, VersionSummary, CreationRecipe, VersionView } from './api-types.ts'

/**
 * 举报入口（P2 §2.2）：目标作品必须公开可读；私有作品 404、禁止 break-glass，
 * 下架作品 410/404。归档作品仍允许举报，因此归档不隐藏入口。
 */
export function shouldOfferReport(work: Pick<WorkCard, 'state' | 'visibility'>): boolean {
  return work.visibility === 'public' && work.state !== 'taken_down'
}

/** 作品话题只在开放的公开讨论面展示；内部 Issues 不会进入社区话题。 */
export function showsTopicsEntry(work: Pick<WorkCard, 'issues' | 'visibility'>): boolean {
  return work.visibility === 'public' && work.issues.enabled && work.issues.visibility === 'public'
}

/** 仅预发布默认空版页也需要作品级收藏入口（不依赖选中版本）。 */
export function shouldOfferEmptyVersionBookmark(work: Pick<WorkCard, 'defaultVersionId' | 'latestVersion'>): boolean {
  return !work.defaultVersionId && work.latestVersion?.prerelease === true
}

/** 预发布整包下载必须二次确认；正式版不增加多余打断。 */
export function requiresPrereleaseConfirmation(version: Pick<VersionSummary, 'prerelease'>): boolean {
  return version.prerelease
}

// Resolve actions against the exact published version. The shape of the package
// only changes the viewer and optional acquisition tools, never the main CTA.
type ShownWork = Pick<WorkCard, 'id' | 'title' | 'kind' | 'visibility' | 'state' | 'allowDownload' | 'packageName'> & {
  owner: { id: string }
}
type ShownVersion = Pick<VersionView, 'id' | 'workId' | 'status' | 'showcase' | 'files'>
function isPublicVersion(work: ShownWork, version: ShownVersion) {
  return (
    work.id === version.workId &&
    work.visibility === 'public' &&
    work.state !== 'taken_down' &&
    version.status === 'published'
  )
}

export function canDownloadVersion(work: ShownWork, version: ShownVersion) {
  return isPublicVersion(work, version) && work.allowDownload && !!work.packageName
}

export function workActions(
  work: ShownWork,
  version: ShownVersion,
  recipe: CreationRecipe | null,
  viewer?: string,
  selectedFile = '',
  exampleIndex = 0,
) {
  const published = isPublicVersion(work, version)
  const active = published && work.state === 'active'
  const own = work.owner.id === viewer
  const current = recipe?.versionId === version.id && recipe.workId === work.id ? recipe : null
  const part = selectedFile ? version.files.findIndex((file) => file.path === selectedFile) + 1 : 0
  const exampleNumber = !selectedFile && version.showcase?.examples?.[exampleIndex] ? exampleIndex + 1 : undefined
  const target: CreationTarget = {
    workId: work.id,
    versionId: version.id,
    title: work.title,
    part: part || undefined,
    exampleNumber,
  }
  const canReuse = active && current?.canReuse && (!selectedFile || part > 0)
  return {
    reuse: canReuse ? target : null,
    like: published,
    share: published,
    recommend: active && !!viewer && !own,
    representative: own && !!current && (active || (published && current.picked)),
    download: canDownloadVersion(work, version),
    acquire: published && work.allowDownload ? handoffKind(work) : null,
    report: shouldOfferReport(work) && !own,
  }
}
