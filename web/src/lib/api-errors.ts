// Localised presentation of stable backend error codes.
//
// The server is the source of truth and returns a readable Chinese `message`.
// English UI maps the common codes it knows; an unknown code always falls back
// to the server message so new backend errors are never hidden. Chinese keeps
// the server message first and only uses the local map when the server omits
// one, so actionable backend wording is never replaced by stale copy.
import type { Language } from './i18n.ts'

const englishApiErrors: Record<string, string> = {
  unauthorized: 'Please sign in to continue.',
  invalid_credentials: 'Incorrect username or password.',
  account_disabled: 'This account has been disabled. Contact an administrator.',
  ldap_not_configured: 'LDAP is not configured on this instance; local sign-in still works.',
  ldap_unavailable: 'The directory service is temporarily unavailable; local sign-in still works.',
  ldap_tls_failed: 'The directory certificate could not be verified. Ask an administrator to check the intranet CA and hostname.',
  ldap_not_admitted: 'This directory account is not admitted to this instance.',
  ldap_identity_unsupported: 'The directory entry has no stable identity attribute, so no account can be linked safely.',
  ldap_already_bound: 'This account already has a directory identity bound.',
  identity_already_bound: 'That directory identity is already bound to another Yaji account; nothing was merged.',
  local_password_required: 'That account has no local password and cannot be used as a binding target.',
  local_password_not_set: 'This directory-only account has no local password yet.',
  registration_disabled: 'Self-service registration is disabled on this instance.',
  forbidden: 'Your account is not allowed to do this.',
  not_found: 'The requested object does not exist or is not visible to you.',
  version_not_found: 'The requested version does not exist, is malformed, was withdrawn or quarantined. Fixed links never switch to another version.',
  invalid_version_query: 'The version parameter is malformed; fixed links never switch to another version.',
  invalid_artifact: 'The work package did not pass validation. Check the reported location and file contents.',
  csrf_invalid: 'The session security check failed. Refresh the page or sign in again, then retry.',
  insufficient_scope: 'The access token lacks the required scope.',
  approval_required: 'This action requires another administrator’s approval.',
  invalid_fixed_version: 'The selected fix version is not valid for this feedback.',
  idempotency_conflict: 'A different request was already recorded with the same idempotency key.',
  rate_limited: 'Too many attempts. Please wait and try again.',
  conflict: 'The object changed. Refresh and try again.',
  stale: 'The object was changed by someone else. Refresh and try again.',
  unsupported: 'This file type or content is not supported.',
  invalid: 'The request failed validation.',
  internal: 'The server could not complete the request.',
  network_error: 'Cannot reach the Yaji service. Check that it is running and your network.',
  client_error: 'The operation did not complete. Please try again.',
  preview_disabled: 'Preview is disabled on this instance.',
  preview_unavailable: 'No usable preview URL was returned for this version.',
  // ---- P1 publish / governance / registry --------------------------------
  slug_taken: 'That package name is taken by another work of yours. Pick another slug; suggestions are available.',
  slug_locked: 'The package name is locked after the first publish and cannot be changed.',
  kind_mismatch: 'The version content conflicts with the work type. Confirm the type before publishing.',
  kind_pending: 'The work type is not resolved yet. Upload a first version and retry.',
  legal_confirmation_required: 'Confirm the copyright and license before publishing a public work.',
  license_conflict: 'The package LICENSE differs from the declaration. Choose the license manually.',
  invalid_license: 'The license declaration is invalid. Check the SPDX ID or custom license fields.',
  no_stable_version: 'This work has no stable version. Choose a pre-release or an exact version.',
  no_prerelease: 'This work has no pre-release version.',
  work_archived: 'This work is archived and read-only. Restore it first.',
  work_taken_down: 'This work was taken down and is no longer distributed.',
  work_quarantined: 'This version is suspended from distribution.',
  unknown_field: 'This request contains a field that is no longer supported. Refresh the page and retry with the current form.',
  upload_incomplete: 'The upload is incomplete. Upload the missing parts and retry.',
  upload_part_mismatch: 'A part size or digest did not match. Upload that part again.',
  upload_expired: 'The upload session expired. Start the upload again.',
  invalid_package_name: 'The package name is malformed; expected @owner/slug.',
  moderation_action_missing: 'The moderation action for this work is missing, so it cannot be restored. Refresh and retry.',
  sha256_unavailable: 'This browser cannot compute SHA-256, so the package cannot be verified or uploaded.',
  upload_mode_mismatch: 'The server did not return a multipart upload session. Retry or choose a single file under 10 MiB.',
}

const chineseApiErrors: Record<string, string> = {
  unauthorized: '请登录后再继续。',
  invalid_credentials: '用户名或密码不正确。',
  account_disabled: '账号已被停用，请联系管理员。',
  forbidden: '当前账号没有执行此操作的权限。',
  not_found: '对象不存在或对你不可见。',
  version_not_found: '该版本不存在、格式错误、已撤回或已隔离；固定链接不会自动改选其他版本。',
  invalid_version_query: '版本参数格式不正确；固定链接不会自动改选其他版本。',
  invalid_artifact: '作品包未通过校验，请检查提示位置与文件内容。',
  csrf_invalid: '会话安全校验失败，请刷新页面或重新登录后再试。',
  approval_required: '该操作需要另一名管理员批准。',
  idempotency_conflict: '同一幂等键已记录过不同请求，请刷新后重试。',
  rate_limited: '操作过于频繁，请稍后重试。',
  conflict: '对象状态已变化，请刷新后重试。',
  stale: '对象已被他人修改，请刷新后重试。',
  unsupported: '不支持该文件类型或内容。',
  invalid: '请求未通过校验。',
  internal: '服务端处理失败。',
  network_error: '无法连接雅集服务，请确认服务已启动并检查网络。',
  preview_unavailable: '该版本没有返回可用的预览地址。',
  // ---- P1 publish / governance / registry --------------------------------
  slug_taken: '包名已被占用，请换一个 slug；服务端会给出可用建议。',
  slug_locked: '首次发布后包名不可修改。',
  kind_mismatch: '版本内容与作品类型冲突，请确认类型后再发布。',
  kind_pending: '作品类型尚未识别，请先上传首个版本。',
  legal_confirmation_required: '发布公开作品前必须确认版权与协议。',
  license_conflict: '包内 LICENSE 与声明不一致，请手动选择协议。',
  invalid_license: '协议声明不合法，请检查 SPDX ID 或自定义协议字段。',
  no_stable_version: '该作品没有正式版，请选择预发布或精确版本。',
  no_prerelease: '该作品没有预发布版本。',
  work_archived: '作品已归档，仅只读；请先恢复作品。',
  work_taken_down: '作品已下架，停止分发。',
  work_quarantined: '该版本已暂停分发。',
  unknown_field: '请求包含不再支持的字段，请刷新页面后使用当前表单重试。',
  upload_incomplete: '上传分片不完整，请补传后重试。',
  upload_part_mismatch: '分片大小或摘要不匹配，请重新上传该分片。',
  upload_expired: '上传会话已过期，请重新开始上传。',
  invalid_package_name: '包名格式无效，应为 @owner/slug。',
  moderation_action_missing: '找不到该作品的治理动作，无法恢复；请刷新后重试。',
  sha256_unavailable: '当前浏览器不支持 SHA-256，无法校验或上传作品包。',
  upload_mode_mismatch: '服务端没有返回分片上传会话；请重试，或改用 10 MiB 以内的单文件。',
}

export type ErrorLike = { code?: unknown; message?: unknown }

function messageOf(error: ErrorLike | null | undefined): string {
  if (!error) return ''
  return typeof error.message === 'string' ? error.message : ''
}

/**
 * Map a structured API error to the current locale. Unknown codes and errors
 * without a code keep the server-provided message verbatim.
 */
export function localizeApiErrorMessage(error: unknown, language: Language): string {
  const candidate = typeof error === 'object' && error !== null ? (error as ErrorLike) : null
  const message = messageOf(candidate)
  const code = typeof candidate?.code === 'string' ? candidate.code : ''
  if (language !== 'en-US') {
    return message || chineseApiErrors[code] || '操作未完成，请稍后重试。'
  }
  return englishApiErrors[code] ?? (message || 'The operation did not complete. Please try again.')
}

export function englishApiErrorFor(code: string): string | undefined {
  return englishApiErrors[code]
}

export function chineseApiErrorFor(code: string): string | undefined {
  return chineseApiErrors[code]
}
