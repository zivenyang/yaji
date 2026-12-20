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
  invalid_range: 'The statistics range must be one of 7d, 30d or 90d.',
  approval_required: 'This action requires another administrator’s approval.',
  idempotency_conflict: 'A different request was already recorded with the same idempotency key.',
  processing: 'Your request is still being processed. Retry the same request.',
  retry_same_key: 'The result is uncertain. Retry the same request.',
  outcome_unknown: 'The result is unknown. Check the current state before continuing.',
  topic_not_found: 'This topic does not exist or is no longer visible to you.',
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
  snapshot_required: 'Review the current impact before submitting this change.',
  target_changed: 'The target changed. Review the current impact before you proceed.',
  invalid_fixed_version: 'Choose a published fix released after the reported version.',
  issue_closed: 'This issue has already been closed.',
  secret_detected: 'A credential scan blocked public release.',
  legal_confirmation_required: 'Confirm the copyright and license before publishing a public work.',
  license_conflict: 'The package LICENSE differs from the declaration. Choose the license manually.',
  invalid_license: 'The license declaration is invalid. Check the SPDX ID or custom license fields.',
  no_stable_version: 'This work has no stable version. Choose a pre-release or an exact version.',
  no_prerelease: 'This work has no pre-release version.',
  work_archived: 'This work is archived and read-only. Restore it first.',
  work_taken_down: 'This work is inaccessible or has been taken down.',
  work_quarantined: 'This version is suspended from distribution.',
  unknown_field: 'This request contains a field that is no longer supported. Refresh the page and retry with the current form.',
  upload_incomplete: 'The upload is incomplete. Upload the missing parts and retry.',
  upload_part_mismatch: 'A part size or digest did not match. Upload that part again.',
  upload_expired: 'The upload session expired. Start the upload again.',
  invalid_package_name: 'The package name is malformed; expected @owner/slug.',
  moderation_action_missing: 'The moderation action for this work is missing, so it cannot be restored. Refresh and retry.',
  sha256_unavailable: 'This browser cannot compute SHA-256, so the package cannot be verified or uploaded.',
  upload_mode_mismatch: 'The server did not return a multipart upload session. Retry or choose a single file under 10 MiB.',
  // ---- P2 issues / reports / notifications / mirror ------------------------
  issue_not_found: 'This issue does not exist or is not visible to you. Return to the work and reload the list.',
  issue_locked: 'This issue is locked; only the work owner or an administrator can comment. You can still read it.',
  issues_disabled: 'Issues are disabled for this work, so new issues and comments are closed.',
  invalid_state: 'The requested state change is not allowed (for example, an archived work or an invalid fix version). Refresh and retry.',
  report_not_open: 'This report was already decided; refresh the queue before handling it again.',
  report_not_found: 'This report does not exist or is not visible to administrators.',
  comment_not_found: 'This comment does not exist or was already deleted. Refresh the issue.',
  origin_unavailable: 'The mirror origin is unreachable and the object is not cached. Check the mirror status and retry later.',
  mirror_integrity_error: 'The mirror cache failed its integrity check and was discarded. Do not serve these bytes; re-sync from the origin.',
  method_not_allowed: 'This mirror only allows read requests (GET/HEAD).',
  invalid_mirror_token: 'The mirror admin token is invalid or missing.',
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
  processing: '请求正在处理中，请使用原请求重试。',
  retry_same_key: '结果尚未确认，请使用原请求重试。',
  outcome_unknown: '请求结果未知，请先核对当前状态。',
  topic_not_found: '话题不存在或对你不可见。',
  rate_limited: '操作过于频繁，请稍后重试。',
  conflict: '对象状态已变化，请刷新后重试。',
  stale: '对象已被他人修改，请刷新后重试。',
  unsupported: '不支持该文件类型或内容。',
  invalid: '请求未通过校验。',
  internal: '服务端处理失败。',
  network_error: '无法连接雅集服务，请确认服务已启动并检查网络。',
  preview_unavailable: '该版本没有返回可用的预览地址。',
  invalid_range: '统计范围仅支持 7 天、30 天或 90 天。',
  // ---- P1 publish / governance / registry --------------------------------
  slug_taken: '包名已被占用，请换一个 slug；服务端会给出可用建议。',
  slug_locked: '首次发布后包名不可修改。',
  kind_mismatch: '版本内容与作品类型冲突，请确认类型后再发布。',
  kind_pending: '作品类型尚未识别，请先上传首个版本。',
  snapshot_required: '请先核对本次操作的影响，再提交。',
  target_changed: '目标已变化，请重新核对影响。',
  invalid_fixed_version: '请选择晚于反馈版本发布的修复版。',
  issue_closed: '该问题已关闭。',
  secret_detected: '版本的凭据扫描未通过，暂不能公开。',
  legal_confirmation_required: '发布公开作品前必须确认版权与协议。',
  license_conflict: '包内 LICENSE 与声明不一致，请手动选择协议。',
  invalid_license: '协议声明不合法，请检查 SPDX ID 或自定义协议字段。',
  no_stable_version: '该作品没有正式版，请选择预发布或精确版本。',
  no_prerelease: '该作品没有预发布版本。',
  work_archived: '作品已归档，仅只读；请先恢复作品。',
  work_taken_down: '该作品不可访问或已下架。',
  work_quarantined: '该版本已暂停分发。',
  unknown_field: '请求包含不再支持的字段，请刷新页面后使用当前表单重试。',
  upload_incomplete: '上传分片不完整，请补传后重试。',
  upload_part_mismatch: '分片大小或摘要不匹配，请重新上传该分片。',
  upload_expired: '上传会话已过期，请重新开始上传。',
  invalid_package_name: '包名格式无效，应为 @owner/slug。',
  moderation_action_missing: '找不到该作品的治理动作，无法恢复；请刷新后重试。',
  sha256_unavailable: '当前浏览器不支持 SHA-256，无法校验或上传作品包。',
  upload_mode_mismatch: '服务端没有返回分片上传会话；请重试，或改用 10 MiB 以内的单文件。',
  // ---- P2 issues / reports / notifications / mirror ------------------------
  issue_not_found: '该 Issue 不存在或对你不可见；请返回作品页刷新列表。',
  issue_locked: '该 Issue 已锁定，只有作品所有者或管理员可以评论；仍可只读查看。',
  issues_disabled: '该作品已关闭 Issues，不能再新建或评论。',
  invalid_state: '当前状态不允许该操作（例如作品已归档或修复版本不合法）；请刷新后重试。',
  report_not_open: '该举报已处置过；请刷新队列后再操作。',
  report_not_found: '该举报不存在或对管理员不可见。',
  comment_not_found: '该评论不存在或已删除；请刷新 Issue。',
  origin_unavailable: '镜像源站不可达且对象未缓存；请检查镜像状态后重试。',
  mirror_integrity_error: '镜像缓存完整性校验失败并已丢弃；不得返回坏字节，请从源站重新同步。',
  method_not_allowed: '镜像只允许只读请求（GET/HEAD）。',
  invalid_mirror_token: '镜像管理令牌无效或缺失。',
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
