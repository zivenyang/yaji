import type { CopyrightDeclaration, LegalDetection } from './api-types.ts'

/**
 * Apache 2.0 正文里包含 "copyright owner" 等说明性句子；它们不是版权人。
 * 这些模式只用于展示层清洗，不修改服务端快照。
 */
const BOILERPLATE_COPYRIGHT = [
  /notice that is included in or attached to/i,
  /license to reproduce, prepare derivative works of/i,
  /you must retain, in the source form/i,
  /\[yyyy\]/i,
  /\[name of copyright owner\]/i,
  /copyright owner or entity authorized/i,
  /software distributed under the license is distributed/i,
  /http:\/\/www\.apache\.org\/licenses/i,
]

export function isBoilerplateCopyrightText(value: string): boolean {
  const text = value.trim()
  if (!text) return false
  return BOILERPLATE_COPYRIGHT.some(pattern => pattern.test(text))
}

export function visibleCopyrightNotices(notices: string[]): string[] {
  return [...new Set(notices.filter(notice => !isBoilerplateCopyrightText(notice)))]
}

/** 版权持有人若只从 Apache 正文误命中，展示为「未声明」而不是伪造人名。 */
export function sanitizeCopyright(copyright: CopyrightDeclaration | null): CopyrightDeclaration | null {
  if (!copyright) return null
  const holder = isBoilerplateCopyrightText(copyright.holder) ? '' : copyright.holder.trim()
  const notice = isBoilerplateCopyrightText(copyright.notice) ? '' : copyright.notice.trim()
  const years = /\[|yyyy/i.test(copyright.years) ? '' : copyright.years.trim()
  if (!holder && !years && !notice) return null
  return { holder, years, notice, files: copyright.files }
}

/** 刷新后优先使用版本详情里的完整 legalDetection，而不是旧的上传响应。 */
export function chooseLegalDetection(
  uploadDetection: LegalDetection | null | undefined,
  detailDetection: LegalDetection | null | undefined,
): LegalDetection | null {
  if (detailDetection && (detailDetection.license || detailDetection.copyright || detailDetection.warnings.length)) return detailDetection
  return uploadDetection ?? detailDetection ?? null
}
