// 包标识 `@owner/slug@version` 的纯函数工具（artifact-registry.md §0）。
//
// 这些函数不在运行时生成拼音：slug 由服务端用离线拼音词典生成，Web 只负责
// 展示、校验与拼接引用。浏览器不猜测服务端候选，也不做本地重名检测。
import type { VersionSummary, VersionView } from './api-types.ts'

const PACKAGE_NAME = /^@([a-z0-9][a-z0-9._-]{2,31})\/([a-z0-9][a-z0-9._-]{0,63})$/
const SLUG = /^[a-z0-9][a-z0-9._-]{0,63}$/
const SEMVER = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/

export type ParsedPackageName = { owner: string; slug: string }

/** `@owner/slug` → `{owner,slug}`；非法或缺失返回 null，不做猜测。 */
export function parsePackageName(packageName: string | null | undefined): ParsedPackageName | null {
  if (!packageName) return null
  const match = PACKAGE_NAME.exec(packageName.trim())
  if (!match) return null
  return { owner: match[1], slug: match[2] }
}

export function isValidSlug(value: string): boolean {
  return SLUG.test(value.trim())
}

export function packageSlug(packageName: string | null | undefined): string | null {
  return parsePackageName(packageName)?.slug ?? null
}

/** 版本号是否带 SemVer 预发布后缀（`v1.2.0-rc.1`）。 */
export function isPrereleaseSemver(semver: string): boolean {
  const match = SEMVER.exec(semver.trim())
  return !!match?.[4]
}

/**
 * 规范版本形式不带前导 `v`（artifact-registry.md §0.2）。只做展示/引用
 * 归一化，不比较优先级——优先级由服务端计算。
 */
export function normalizeSemver(semver: string): string {
  return semver.trim().replace(/^v/i, '')
}

/** `@owner/slug@1.2.0`；version 可以是版本号、latest 或 next。 */
export function packageRef(packageName: string | null | undefined, version: string): string {
  if (!packageName) return ''
  const clean = version === 'latest' || version === 'next' ? version : normalizeSemver(version)
  return `${packageName}@${clean}`
}

/** 安装/分享指引锁定精确版本，不使用 latest/next（§6.2）。 */
export function fixedPackageRef(packageName: string | null | undefined, version: VersionSummary | VersionView | null): string {
  if (!packageName || !version) return ''
  return packageRef(packageName, version.semver)
}

export function packageApiPath(owner: string, slug: string): string {
  return `/api/packages/${encodeURIComponent(owner)}/${encodeURIComponent(slug)}`
}

/** 确定性 tarball 下载地址；真实 API 为 GET 直接返回附件字节，不是票据 JSON。 */
export function packageDistUrl(packageName: string | null | undefined, version: string): string {
  const parsed = parsePackageName(packageName)
  if (!parsed) return ''
  return `${packageApiPath(parsed.owner, parsed.slug)}/${encodeURIComponent(normalizeSemver(version))}/dist`
}

/** Registry 只读文件地址（公开、未下架、已发布版本）；路径按段编码。 */
export function registryFileUrl(packageName: string | null | undefined, version: string, filePath: string): string {
  const parsed = parsePackageName(packageName)
  if (!parsed || !filePath) return ''
  const encodedPath = filePath.split('/').filter(Boolean).map(encodeURIComponent).join('/')
  return `${registryApiPath(parsed.owner, parsed.slug)}/${encodeURIComponent(normalizeSemver(version))}/files/${encodedPath}`
}

export function registryApiPath(owner: string, slug: string): string {
  return `/api/registry/packages/${encodeURIComponent(owner)}/${encodeURIComponent(slug)}`
}

/** slug 编辑框的客户端格式校验；重名/保留名仍由服务端 availability 判定。 */
export function validateSlugInput(value: string): 'empty' | 'invalid' | null {
  const clean = value.trim()
  if (!clean) return 'empty'
  return isValidSlug(clean) ? null : 'invalid'
}
