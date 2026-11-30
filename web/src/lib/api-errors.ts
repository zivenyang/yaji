// Localised presentation of stable backend error codes.
//
// The server is the source of truth and returns a readable Chinese `message`.
// English UI maps the common codes it knows; an unknown code always falls back
// to the server message so new backend errors are never hidden.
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
  version_not_found: 'The requested version does not exist, is malformed, or was removed. Fixed links do not fall back.',
  invalid_version_query: 'The version parameter is malformed; fixed links do not fall back to the recommended version.',
  invalid_artifact: 'The artifact did not pass validation. Check the reported location and file contents.',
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
  if (language !== 'en-US') {
    return message || '操作未完成，请稍后重试。'
  }
  const code = typeof candidate?.code === 'string' ? candidate.code : ''
  return englishApiErrors[code] ?? (message || 'The operation did not complete. Please try again.')
}

export function englishApiErrorFor(code: string): string | undefined {
  return englishApiErrors[code]
}
