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
    if (target.origin === origin) return classifyViewPath(currentPath, currentSearch)
    return classifyExternalHost(target.hostname)
  } catch {
    return undefined
  }
}

function saveSource(source: string | undefined): void {
  if (!source) return
  try { sessionStorage.setItem(viewSourceStorageKey, source) } catch { /* private mode */ }
}

/** Remember document.referrer and the last clicked in-app link (capture phase). */
export function installViewSourceTracking(): void {
  if (typeof document === 'undefined' || typeof window === 'undefined') return
  try {
    saveSource(classifyViewUrl(document.referrer, window.location.origin))
    document.addEventListener('click', event => {
      const target = event.target
      const anchor = target instanceof Element ? target.closest('a[href]') : null
      if (!(anchor instanceof HTMLAnchorElement)) return
      saveSource(classifyLinkClick(anchor.href, window.location.pathname, window.location.search, window.location.origin))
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
