import type { CopyrightDeclaration, LegalDetection } from './api-types.ts'
import type { MessageKey, Translate } from './i18n.ts'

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


const LEGAL_WARNING_RULES: { match: RegExp; key: MessageKey }[] = [
  { match: /发现多个版权持有人/, key: 'legal.warning.multipleCopyright' },
  { match: /结构化协议声明与包内协议文件不一致/, key: 'legal.warning.licenseConflict' },
  { match: /包内多个协议文件不一致/, key: 'legal.warning.multipleLicenseFiles' },
  { match: /协议文件文本指纹存在歧义/, key: 'legal.warning.fingerprintAmbiguous' },
  { match: /多个文件声明的 SPDX-License-Identifier 不一致/, key: 'legal.warning.spdxIdentifiersDiffer' },
  { match: /SPDX 头包含复杂表达式或未收录协议/, key: 'legal.warning.spdxExpression' },
  { match: /SPDX 头声明的协议与当前建议不一致/, key: 'legal.warning.spdxMismatch' },
  { match: /版权预填内容超过长度上限/, key: 'legal.warning.copyrightTruncated' },
  { match: /结构化版权声明与包内版权行不一致/, key: 'legal.warning.copyrightConflict' },
  { match: /协议文件未提供原始内容/, key: 'legal.warning.licenseWithoutContent' },
  { match: /发现非包根协议文件/, key: 'legal.warning.nestedLicense' },
]

/** 服务端法务 warning 是中文；英文 UI 映射为等价提示，未知 warning 保留原文。 */
export function localizeLegalWarning(t: Translate, warning: string): string {
  const rule = LEGAL_WARNING_RULES.find(candidate => candidate.match.test(warning))
  return rule ? t(rule.key) : warning
}
