// Which tenant a page is operating on.
//
// Tenant admin pages live under /t/<tenantId>/admin/..., so the URL says which
// tenant a page belongs to: links can be shared and bookmarked, and two tabs
// can work on two tenants. Storage only remembers the tenant used last, to
// resolve an old-style /admin/... link that carries no tenant.
//
// sessionStorage keeps a tab's own last tenant, so a new tab (which copies it)
// and other tabs do not overwrite each other's.

const KEY = 'tenantId'
const NAME_KEY = 'tenantName'

export function getTenantId() {
  return sessionStorage.getItem(KEY) || localStorage.getItem(KEY) || null
}

export function getTenantName() {
  return sessionStorage.getItem(NAME_KEY) || localStorage.getItem(NAME_KEY) || ''
}

export function setTenant(id, name = '') {
  const value = String(id)
  sessionStorage.setItem(KEY, value)
  localStorage.setItem(KEY, value)
  if (name) {
    sessionStorage.setItem(NAME_KEY, name)
    localStorage.setItem(NAME_KEY, name)
  }
}

// Forget every trace of tenant scope, for sign-out.
export function forgetTenant() {
  sessionStorage.removeItem(KEY)
  sessionStorage.removeItem(NAME_KEY)
  localStorage.removeItem(KEY)
  localStorage.removeItem(NAME_KEY)
}

// System pages act on the whole platform, so they never carry a tenant scope.
export function isSystemPath(path = window.location.pathname) {
  return path === '/system' || path.startsWith('/system/')
}

const TENANT_PATH = /^\/t\/(\d+)(?=\/|$)/

// The tenant named in a /t/<id>/... path, or null.
export function tenantFromPath(path = window.location.pathname) {
  return path.match(TENANT_PATH)?.[1] ?? null
}

export function isTenantAdminPath(path = window.location.pathname) {
  return /^\/t\/\d+\/admin(\/|$|\?|#)/.test(path)
}

// Turn an unscoped tenant admin path ("/admin/extensions/5?tab=x") into its
// URL for a tenant ("/t/3/admin/extensions/5?tab=x"). Other paths, and the
// admin login page, are returned unchanged.
export function scopedAdminPath(path, tenantId) {
  if (!tenantId || typeof path !== 'string') return path
  if (path.startsWith('/admin/login')) return path
  if (path === '/admin' || /^\/admin[/?#]/.test(path)) return `/t/${tenantId}${path}`
  return path
}

// The tenant requests from the current page should be scoped to, if any:
// none on system pages, the URL's tenant on tenant pages, otherwise (the
// phone portal) the signed-in user's own tenant.
export function activeTenantId(path = window.location.pathname) {
  if (isSystemPath(path)) return null
  return tenantFromPath(path) ?? getTenantId()
}
