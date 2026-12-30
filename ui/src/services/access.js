// What the signed-in admin may see and change. An admin in a permission
// group has some areas of the tenant admin; everyone else has them all. The
// API decides (router/admin_areas.go); this hides what it would refuse.
//
// An area is a key such as 'hours', a list of which any one will do, or
// 'full' for what only admins with full access have. Nothing is limited until the
// profile says so, so pages don't flicker for those with full access.
import { useAuth } from './auth'
import { TENANT_MENU } from '@/components/layout/menus'

export const FULL = 'full'

export function allows(user, area, level = 'view') {
  const access = user?.role === 'tenant_admin' ? user.access : null
  if (!area || !access || access.full) return true
  if (area === FULL) return false
  return [].concat(area).some((a) => {
    const has = access.areas?.[a]
    return has === 'manage' || (has === 'view' && level === 'view')
  })
}

const auth = useAuth()

// can('hours') for seeing, can('hours', 'manage') for changing.
export const can = (area, level) => allows(auth.state.user, area, level)
export const hasFullAccess = () => can(FULL)
export const groupName = () => (hasFullAccess() ? '' : auth.state.user?.access?.group || '')

const ITEMS = TENANT_MENU.flatMap((g) => g.items)
const inside = (path, page) => path === page || path.startsWith(page + '/')

// The menu entry a tenant admin page belongs to: the one with the longest
// path before it.
export function menuItemOf(path) {
  const p = path.replace(/^\/t\/\d+/, '').replace(/(.)\/$/, '$1')
  if (p === '/admin') return ITEMS.find((i) => i.to === '/admin')
  let best, length = 0
  for (const i of ITEMS) {
    for (const page of [i.to, ...(i.pages || [])]) {
      if (page !== '/admin' && page.length > length && inside(p, page)) [best, length] = [i, page.length]
    }
  }
  return best
}

// Where to go instead of a page the user can't see, or '' when it's fine.
export function insteadOf(path, user) {
  const item = menuItemOf(path)
  if (!item || allows(user, item.area)) return ''
  return ITEMS.find((i) => allows(user, i.area))?.to || '/admin/account'
}
