// 版本文件读取与预览入口选择（真实 API 对齐）。
//
// 真实 seed 实例里：
// - VersionPreview.kind=document/file 时 entryPath 可能为 null；
// - GET /api/works/{id}/versions/{id}/file 目前返回 404（后端待修）；
// - GET /api/registry/packages/{owner}/{slug}/{version}/files/{path} 对公开已发布版本可用。
// 因此公开已发布版本优先走契约内的 Registry 只读文件路由，其余仍走 works 文件
// 路由；不伪造内容，失败就展示现有错误状态。
import { api, isApiError } from './api.ts'
import type { VersionView, WorkCard } from './api-types.ts'

const DOCUMENT_CANDIDATES = [
  /(^|\/)(readme)\.(md|markdown|txt|html?)$/i,
  /(^|\/)(index)\.(md|markdown|txt|html?)$/i,
  /(^|\/)(skill)\.md$/i,
  /(^|\/)(prompt)\.(md|markdown|txt)$/i,
  /\.(md|markdown|txt)$/i,
  /\.(html?)$/i,
]

function firstMatch(version: VersionView, patterns: readonly RegExp[]): string | null {
  for (const pattern of patterns) {
    const file = version.files.find(entry => pattern.test(entry.path))
    if (file) return file.path
  }
  return null
}

/** 文档/文档集/提示词的预览入口：优先服务端入口，其次主文档候选。 */
export function pickDocumentEntry(version: VersionView): string {
  const explicit = version.preview?.entryPath
  if (explicit) return explicit
  return firstMatch(version, DOCUMENT_CANDIDATES) ?? ''
}

/** 文件版预览（prompt 等）的入口：入口缺失时取第一个文本文件。 */
export function pickFileEntry(version: VersionView): string {
  const explicit = version.preview?.entryPath
  if (explicit) return explicit
  return firstMatch(version, [/(^|\/)(prompt)\.(md|markdown|txt)$/i, /\.(md|markdown|txt)$/i]) ?? ''
}

export function isPublicPublished(work: WorkCard, version: VersionView): boolean {
  return work.visibility === 'public' && version.status === 'published'
}

/** 读取版本内文本：公开已发布优先 Registry，404 时回退 works 路由。 */
/** 详情响应里已授权的只读正文：不再触发文件/下载请求。 */
export function embeddedFileText(version: Pick<VersionView, 'files'>, path: string): string | undefined {
  return version.files.find(file => file.path === path)?.text
}

export async function readVersionFileText(work: WorkCard, version: VersionView, path: string): Promise<string> {
  if (!path) throw new Error('该版本没有可读取的预览入口。')
  const embedded = embeddedFileText(version, path)
  if (embedded !== undefined) return embedded
  if (isPublicPublished(work, version) && work.packageName) {
    try {
      return await api.registryFile(work.packageName, version.semver, path)
    } catch (cause) {
      if (!isApiError(cause) || cause.status !== 404) throw cause
    }
  }
  return api.getFile(work.id, version.id, path)
}


/** 目录卡片的主文档：服务端显式 entryPath 优先，其次 README/SKILL/prompt 回退。 */
export function mainDocumentPath(version: Pick<VersionView, 'preview' | 'files'>): string {
  return version.preview?.entryPath || pickDocumentEntry(version as VersionView)
}

/** 文档/文件版的 PDF 入口。站点 HTML 永远优先走 web，不因包内 PDF 抢入口。 */
export function pdfEntryPath(version: Pick<VersionView, 'preview' | 'files'>): string {
  if (version.preview?.kind === 'web') return ''
  const explicit = version.preview?.entryPath
  if (explicit && /\.pdf$/i.test(explicit)) return explicit
  return version.files.find(file => /\.pdf$/i.test(file.path))?.path ?? ''
}

/** Office 文档入口；转换完成后由票据返回 PDF。 */
export function officeEntryPath(version: Pick<VersionView, 'preview' | 'files'>): string {
  if (version.preview?.kind === 'web') return ''
  const explicit = version.preview?.entryPath
  if (explicit && /\.(docx|xlsx|pptx)$/i.test(explicit)) return explicit
  return version.files.find(file => /\.(docx|xlsx|pptx)$/i.test(file.path))?.path ?? ''
}

/** 只有带具体入口的 web 预览才能走票据沉浸页；PDF 另有原生阅读 iframe。 */
export function canOpenImmersivePreview(version: Pick<VersionView, 'preview'>): boolean {
  return version.preview?.kind === 'web' && !!version.preview.entryPath
}
