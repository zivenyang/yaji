import type { WorkCard } from './api-types.ts'

/** 下载与只读文本是两种授权；allowDownload=false 时 owner 仍可管理。 */
export function canDownloadPackage(work: Pick<WorkCard, 'allowDownload' | 'capabilities'>): boolean {
  return work.allowDownload || work.capabilities.canEdit
}

export function canReadVersionText(work: Pick<WorkCard, 'allowDownload' | 'capabilities'>): boolean {
  return canDownloadPackage(work)
}

export function shouldShowMobileDownload(work: Pick<WorkCard, 'allowDownload' | 'capabilities'>, versionId: string | null | undefined): boolean {
  return !!versionId && canDownloadPackage(work)
}
