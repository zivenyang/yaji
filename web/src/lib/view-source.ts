// Navigation source tracking for Web detail view statistics.
//
// The server only stores a short referrer category (feed/search/user/direct/
// external:<domain>), never a URL. SPA navigation changes the URL before the
// detail request is issued, so the request Referer alone is usually the detail
// page itself. This module remembers the last same-tab navigation source and
// hands it to the detail request as X-Yaji-Referrer-Source. The server validates
// the value again; it only affects statistics, never authorization.

export const viewSourceStorageKey = 'yaji.view-source'
export const viewSourceHeader = 'X-Yaji-Referrer-Source'

const externalHostRe = /^[a-z0-9](?:[a-z0-9.-]{0,118}[a-z0-9])?$/

/** Only the work detail route itself (not issues/analytics/files) counts as a view entry. */
export function isWorkDetailPath(pathname: string): boolean {
  return /^\/works\/[^/]+\/?$/.test(pathname)
}

/** Classify a same-tab internal URL path (without raw URL persistence). */
export function classifyViewPath(pathname: string, search = ''): string {
  const query = search.startsWith('?') ? search.slice(1) : search
  if (pathname === '/search' || pathname.startsWith('/search/')) return 'search'
  if (pathname === '/' || pathname === '') {
    return new URLSearchParams(query).get('q')?.trim() ? 'search' : 'feed'
  }
  if (pathname.startsWith('/users/')) return 'user'
  return 'direct'
}

/** Classify a full URL (document.referrer) without keeping it. */
export function classifyViewUrl(raw: string, origin: string): string | undefined {
  if (!raw) return undefined
  try {
    const url = new URL(raw, origin)
    if (url.origin === origin) return classifyViewPath(url.pathname, url.search)
    return classifyExternalHost(url.hostname)
  } catch {
    return undefined
  }
}

function classifyExternalHost(hostname: string): string | undefined {
  const host = hostname.toLowerCase().replace(/\.$/, '')
  if (!host || host.length > 120 || !externalHostRe.test(host)) return undefined
  return `external:${host}`
}

/**
 * Classify a link click: internal links inherit the current page's category
 * (feed/search/user), external links keep only their domain.
 */
export function classifyLinkClick(href: string, currentPath: string, currentSearch: string, origin: string): string | undefined {
  try {
    const target = new URL(href, origin)
    if (target.origin !== origin) return classifyExternalHost(target.hostname)
    if (!isWorkDetailPath(target.pathname)) return undefined
    return classifyViewPath(currentPath, currentSearch)
  } catch {
    return undefined
  }
}

function saveSource(source: string | undefined): void {
  if (!source) return
  try { sessionStorage.setItem(viewSourceStorageKey, source) } catch { /* private mode */ }
}

function clearSource(): void {
  try { sessionStorage.removeItem(viewSourceStorageKey) } catch { /* private mode */ }
}

/** Remember document.referrer and the last clicked in-app link (capture phase). */
export function installViewSourceTracking(): void {
  if (typeof document === 'undefined' || typeof window === 'undefined') return
  try {
    saveSource(classifyViewUrl(document.referrer, window.location.origin))
    document.addEventListener('click', event => {
      // 新标签/新窗口/中键不是同 tab 详情导航，不能把来源留给之后的详情页。
      if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
        clearSource()
        return
      }
      const target = event.target
      const anchor = target instanceof Element ? target.closest('a[href]') : null
      if (!(anchor instanceof HTMLAnchorElement)) return
      const source = classifyLinkClick(anchor.href, window.location.pathname, window.location.search, window.location.origin)
      // 只有同 tab 站内详情导航才携带分类；出站/新窗口/其他站内页面一律清空待消费值。
      if (source && !source.startsWith('external:')) saveSource(source)
      else clearSource()
    }, true)
  } catch {
    // Tracking must never break navigation.
  }
}

/** Consume the pending source once (detail page mount); empty means server fallback. */
export function consumeViewReferrerSource(): string | undefined {
  try {
    const value = sessionStorage.getItem(viewSourceStorageKey) ?? ''
    sessionStorage.removeItem(viewSourceStorageKey)
    return value || undefined
  } catch {
    return undefined
  }
}
