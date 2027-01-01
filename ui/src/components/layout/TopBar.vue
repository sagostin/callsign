<template>
  <div class="topbar" :class="mode">
    <!-- Left: jump-to search over this scope's pages (and tenants, for system admins) -->
    <div class="topbar-left">
      <div class="search-bar" :class="{ expanded: searchOpen }">
        <SearchIcon class="search-icon" aria-hidden="true" />
        <input
          ref="searchInput"
          type="text"
          v-model="searchQuery"
          :placeholder="searchPlaceholder"
          role="combobox"
          aria-autocomplete="list"
          :aria-expanded="searchOpen && searchResults.length > 0"
          aria-controls="topbar-search-results"
          :aria-activedescendant="searchOpen && searchResults.length ? `search-opt-${activeResult}` : undefined"
          aria-label="Go to a page"
          @focus="openSearch"
          @blur="closeSearch"
          @keydown="onSearchKeydown"
        >
        <kbd class="search-shortcut" v-if="!searchOpen" aria-hidden="true">{{ shortcutLabel }}</kbd>

        <ul
          v-if="searchOpen && searchQuery.trim()"
          id="topbar-search-results"
          class="search-results"
          role="listbox"
          aria-label="Matching pages"
        >
          <li
            v-for="(item, i) in searchResults"
            :id="`search-opt-${i}`"
            :key="item.key"
            role="option"
            :aria-selected="i === activeResult"
            class="search-result"
            :class="{ active: i === activeResult }"
            @mousedown.prevent="runResult(item)"
            @mousemove="activeResult = i"
          >
            <span class="result-label">{{ item.label }}</span>
            <span class="result-group">{{ item.group }}</span>
          </li>
          <li v-if="!searchResults.length" class="search-empty" role="presentation">
            No page matches “{{ searchQuery.trim() }}”
          </li>
        </ul>
      </div>
    </div>

    <!-- Centre: the scope this tab works on. System admins switch here. -->
    <div class="topbar-center" v-if="auth.permissions.isSystemAdmin()">
      <div class="tenant-selector" :class="{ system: selectedContext === 'system' }">
        <span class="tenant-badge" aria-hidden="true">
          <GlobeIcon v-if="selectedContext === 'system'" class="tenant-icon" />
          <BuildingIcon v-else class="tenant-icon" />
        </span>
        <select
          v-model="selectedContext"
          @change="handleContextChange"
          class="tenant-select"
          aria-label="Working scope"
          title="Choose whether to manage the whole system or one tenant"
        >
          <option value="system">System (all tenants)</option>
          <optgroup label="Tenants">
            <option v-for="tenant in auth.state.tenants" :key="tenant.id" :value="String(tenant.id)">
              {{ tenant.name }}
            </option>
          </optgroup>
        </select>
        <ChevronDownIcon class="select-chevron" aria-hidden="true" />
      </div>
      <button
        v-if="selectedContext !== 'system'"
        type="button"
        class="exit-scope"
        @click="exitTenant"
        :aria-label="`Leave ${currentTenantName} and return to system administration`"
      >
        <XIcon class="exit-icon" aria-hidden="true" />
        <span>Exit tenant</span>
      </button>
    </div>

    <!-- Right: actions and the signed-in user -->
    <div class="topbar-right">
      <div class="quick-actions">
        <button class="action-btn" type="button" @click="showHelpModal = true" title="Keyboard shortcuts" aria-label="Keyboard shortcuts">
          <KeyboardIcon class="action-icon" />
        </button>

        <NotificationCenter />

        <button
          v-if="quickAddItems.length"
          class="action-btn"
          type="button"
          @click="showQuickAddPanel = true"
          title="Create new…"
          aria-label="Create new"
          aria-haspopup="dialog"
        >
          <PlusCircleIcon class="action-icon" />
        </button>
      </div>

      <!-- Tenant admins move between their own phone portal and the admin portal -->
      <div class="portal-links" v-if="auth.permissions.isTenantAdmin() && !auth.permissions.isSystemAdmin() && (!groupName() || auth.state.user?.extension)">
        <button
          type="button"
          class="portal-btn"
          :class="{ active: mode === 'user' }"
          :aria-current="mode === 'user' ? 'page' : undefined"
          @click="$router.push('/')"
        >
          <PhoneIcon class="portal-icon" aria-hidden="true" />
          <span class="portal-label">Phone</span>
        </button>
        <button
          type="button"
          class="portal-btn"
          :class="{ active: mode === 'admin' }"
          :aria-current="mode === 'admin' ? 'page' : undefined"
          @click="$router.push('/admin')"
        >
          <LayoutDashboardIcon class="portal-icon" aria-hidden="true" />
          <span class="portal-label">Admin</span>
        </button>
      </div>

      <div class="user-menu-wrap">
        <button
          type="button"
          class="user-menu"
          aria-haspopup="menu"
          :aria-expanded="showUserDropdown"
          @click.stop="showUserDropdown = !showUserDropdown"
        >
          <span class="user-avatar" aria-hidden="true">{{ userInitials }}</span>
          <span class="user-info">
            <span class="user-name">{{ userName }}</span>
            <span class="user-role">{{ userRole }}</span>
          </span>
          <ChevronDownIcon class="menu-chevron" :class="{ open: showUserDropdown }" aria-hidden="true" />
        </button>

        <Transition name="dropdown">
          <div class="user-dropdown" v-if="showUserDropdown" role="menu" @click.stop v-click-outside="() => showUserDropdown = false">
            <div class="dropdown-header">
              <span class="user-avatar large" aria-hidden="true">{{ userInitials }}</span>
              <div class="dropdown-user-info">
                <span class="name">{{ userName }}</span>
                <span class="email">{{ auth.state.user?.email || userRole }}</span>
              </div>
            </div>
            <div class="dropdown-divider"></div>
            <router-link :to="accountPath" class="dropdown-item" role="menuitem" @click="showUserDropdown = false">
              <ShieldIcon class="dropdown-icon" aria-hidden="true" />
              <span>My account</span>
            </router-link>
            <template v-if="!auth.permissions.isSystemAdmin()">
              <router-link to="/settings" class="dropdown-item" role="menuitem" @click="showUserDropdown = false">
                <UserIcon class="dropdown-icon" aria-hidden="true" />
                <span>My settings</span>
              </router-link>
            </template>
            <div class="dropdown-divider"></div>
            <button type="button" class="dropdown-item logout" role="menuitem" @click="logout">
              <LogOutIcon class="dropdown-icon" aria-hidden="true" />
              <span>Sign out</span>
            </button>
          </div>
        </Transition>
      </div>
    </div>

    <!-- Keyboard shortcuts -->
    <Teleport to="body">
      <Transition name="modal">
        <div v-if="showHelpModal" class="modal-overlay" @click.self="showHelpModal = false">
          <div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="shortcuts-title">
            <div class="modal-header">
              <h2 id="shortcuts-title">Keyboard shortcuts</h2>
              <button class="modal-close-btn" type="button" @click="showHelpModal = false" aria-label="Close">
                <XIcon class="icon-sm" />
              </button>
            </div>
            <dl class="shortcut-list">
              <div class="shortcut-row"><dt><kbd>{{ shortcutLabel }}</kbd> or <kbd>/</kbd></dt><dd>Go to a page{{ auth.permissions.isSystemAdmin() ? ' or tenant' : '' }}</dd></div>
              <div class="shortcut-row"><dt><kbd>↑</kbd> <kbd>↓</kbd> <kbd>Enter</kbd></dt><dd>Pick a search result</dd></div>
              <div class="shortcut-row"><dt><kbd>Esc</kbd></dt><dd>Close a menu, panel or this dialog</dd></div>
              <div class="shortcut-row"><dt><kbd>?</kbd></dt><dd>Show these shortcuts</dd></div>
            </dl>
          </div>
        </div>
      </Transition>
    </Teleport>

    <!-- Create new… -->
    <Teleport to="body">
      <Transition name="panel">
        <div v-if="showQuickAddPanel" class="quickadd-overlay" @click="showQuickAddPanel = false">
          <div class="quickadd-panel" role="dialog" aria-modal="true" aria-labelledby="quickadd-title" @click.stop>
            <div class="quickadd-header">
              <h2 id="quickadd-title">Create new</h2>
              <button class="modal-close-btn" type="button" @click="showQuickAddPanel = false" aria-label="Close">
                <XIcon class="icon-sm" />
              </button>
            </div>
            <div class="quickadd-list">
              <button
                v-for="item in quickAddItems"
                :key="item.route"
                type="button"
                class="quickadd-item"
                @click="handleQuickAdd(item)"
              >
                <component :is="item.icon" class="item-icon" aria-hidden="true" />
                <span>{{ item.label }}</span>
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<script setup>
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuth } from '../../services/auth'
import { can, groupName } from '../../services/access'
import {
  Search as SearchIcon, Globe as GlobeIcon, Building2 as BuildingIcon,
  ChevronDown as ChevronDownIcon, Keyboard as KeyboardIcon,
  PlusCircle as PlusCircleIcon, Phone as PhoneIcon,
  LayoutDashboard as LayoutDashboardIcon,
  User as UserIcon, LogOut as LogOutIcon, X as XIcon,
  Menu as MenuIcon, Mic as MicIcon, Smartphone as SmartphoneIcon,
  Users as UsersIcon, Bell as BellIcon, ShieldCheck as ShieldIcon
} from 'lucide-vue-next'
import NotificationCenter from '@/components/NotificationCenter.vue'
import { isTenantAdminPath, tenantFromPath } from '../../services/tenantContext'

const vClickOutside = {
  mounted(el, binding) {
    el._clickOutside = (event) => {
      if (!(el === event.target || el.contains(event.target))) binding.value()
    }
    document.addEventListener('click', el._clickOutside)
  },
  unmounted(el) {
    document.removeEventListener('click', el._clickOutside)
  }
}

const route = useRoute()
const router = useRouter()
const auth = useAuth()

const mode = computed(() => {
  if (route.path.startsWith('/system')) return 'system'
  if (isTenantAdminPath(route.path)) return 'admin'
  return 'user'
})

// ---------------------------------------------------------------- scope
// The selector always shows where this tab is working: system pages are
// system scope even if a tenant was picked earlier.
const selectedContext = ref('system')
const syncContext = () => {
  selectedContext.value = tenantFromPath(route.path) || 'system'
}
watch(() => route.path, syncContext, { immediate: true })

const currentTenantName = computed(() => {
  const t = auth.state.tenants.find(t => String(t.id) === tenantFromPath(route.path))
  return t?.name || 'this tenant'
})

const goToScope = (tenantId) => router.push(auth.scopeSwitchPath(route.path, tenantId))
const handleContextChange = () => goToScope(selectedContext.value)
const exitTenant = () => goToScope('system')

// ---------------------------------------------------------------- search
const searchInput = ref(null)
const searchQuery = ref('')
const searchOpen = ref(false)
const activeResult = ref(0)
const pageIndex = ref([])

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
const shortcutLabel = isMac ? '⌘K' : 'Ctrl K'

const searchPlaceholder = computed(() => {
  if (mode.value === 'system') return 'Go to page or tenant'
  return 'Go to page'
})

// The sidebar is the source of truth for what this user can reach in this
// scope, so the index is read from it each time search opens.
function buildPageIndex() {
  const seen = new Set()
  const pages = []
  document.querySelectorAll('.sidebar a.nav-item').forEach(a => {
    const path = a.getAttribute('href')
    const label = a.querySelector('.nav-label')?.textContent?.trim()
    if (!path || !label || seen.has(path)) return
    seen.add(path)
    const group = a.closest('.nav-section')?.querySelector('.nav-header')?.textContent?.trim() || ''
    pages.push({ key: `page:${path}`, label, group, path, also: a.dataset.also || '' })
  })
  return pages
}

const searchResults = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return []
  const candidates = [...pageIndex.value]
  if (auth.permissions.isSystemAdmin()) {
    for (const t of auth.state.tenants) {
      candidates.push({ key: `tenant:${t.id}`, label: t.name, group: 'Switch to tenant', tenantId: String(t.id) })
    }
  }
  const scored = []
  for (const c of candidates) {
    const label = c.label.toLowerCase()
    const hay = `${label} ${c.group.toLowerCase()} ${c.also || ''}`
    let score = -1
    if (label.startsWith(q)) score = 0
    else if (label.split(/[\s&-]+/).some(w => w.startsWith(q))) score = 1
    else if (hay.includes(q)) score = 2
    if (score >= 0) scored.push({ c, score })
  }
  return scored.sort((a, b) => a.score - b.score).slice(0, 8).map(s => s.c)
})

watch(searchQuery, () => { activeResult.value = 0 })

function openSearch() {
  pageIndex.value = buildPageIndex()
  searchOpen.value = true
}

function closeSearch() {
  searchOpen.value = false
}

function runResult(item) {
  if (!item) return
  searchQuery.value = ''
  searchInput.value?.blur()
  if (item.tenantId) goToScope(item.tenantId)
  else router.push(item.path)
}

function onSearchKeydown(e) {
  const n = searchResults.value.length
  if (e.key === 'ArrowDown' && n) {
    e.preventDefault(); activeResult.value = (activeResult.value + 1) % n
  } else if (e.key === 'ArrowUp' && n) {
    e.preventDefault(); activeResult.value = (activeResult.value - 1 + n) % n
  } else if (e.key === 'Enter') {
    e.preventDefault(); runResult(searchResults.value[activeResult.value])
  } else if (e.key === 'Escape') {
    searchQuery.value = ''
    searchInput.value?.blur()
  }
}

function isTypingTarget(el) {
  return el && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName))
}

const handleKeydown = (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    searchInput.value?.focus()
    return
  }
  if (e.key === 'Escape') {
    showUserDropdown.value = false
    showHelpModal.value = false
    showQuickAddPanel.value = false
    return
  }
  if (isTypingTarget(e.target) || e.metaKey || e.ctrlKey || e.altKey) return
  if (e.key === '/') {
    e.preventDefault()
    searchInput.value?.focus()
  } else if (e.key === '?') {
    showHelpModal.value = true
  }
}

onMounted(async () => {
  document.addEventListener('keydown', handleKeydown)
  await auth.fetchAvailableTenants()
  syncContext()
})

onUnmounted(() => {
  document.removeEventListener('keydown', handleKeydown)
})

// ---------------------------------------------------------------- user
const showUserDropdown = ref(false)
const userName = computed(() => auth.state.user?.name || auth.state.user?.username || 'User')
const userInitials = computed(() => {
  return userName.value.split(' ').map(n => n[0]).join('').substring(0, 2).toUpperCase()
})
const userRole = computed(() => {
  const role = auth.state.user?.role
  if (role === 'system_admin') return 'System admin'
  if (role === 'tenant_admin') return groupName() || 'Tenant admin'
  return 'User'
})

// Admins' own password and sign-ins: under the system pages for system
// admins, under their tenant for tenant admins.
const accountPath = computed(() => {
  if (auth.permissions.isSystemAdmin()) return '/system/account'
  const tid = auth.state.user?.tenant_id || auth.state.currentTenantId
  return tid ? `/t/${tid}/admin/account` : '/settings'
})

const logout = async () => {
  showUserDropdown.value = false
  const isAdmin = auth.hasRole(['system_admin', 'tenant_admin'])
  await auth.logout()
  router.push(isAdmin ? '/admin/login' : '/login')
}

// ---------------------------------------------------------------- panels
const showHelpModal = ref(false)
const showQuickAddPanel = ref(false)

// Only things that can be created in the current scope, each pointing at a real form.
const quickAddItems = computed(() => {
  if (mode.value !== 'admin') return []
  return [
    { label: 'Extension', route: '/admin/extensions/new', area: 'extensions', icon: PhoneIcon },
    { label: 'Device', route: '/admin/devices/new', area: 'devices', icon: SmartphoneIcon },
    { label: 'Ring group', route: '/admin/ring-groups/new', area: 'inbound', icon: BellIcon },
    { label: 'Queue', route: '/admin/queues/new', area: 'inbound', icon: UsersIcon },
    { label: 'IVR menu', route: '/admin/ivr/menus/new', area: 'inbound', icon: MenuIcon },
    { label: 'Recording', route: '/admin/audio?add=1', area: 'audio', icon: MicIcon },
  ].filter((i) => can(i.area, 'manage'))
})

const handleQuickAdd = (item) => {
  showQuickAddPanel.value = false
  router.push(item.route)
}

watch(() => route.fullPath, () => {
  showUserDropdown.value = false
  showQuickAddPanel.value = false
  nextTick(() => { if (searchOpen.value) pageIndex.value = buildPageIndex() })
})
</script>

<style scoped>
.topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  height: 100%;
  padding: 0 var(--spacing-5);
  background: var(--bg-header);
  border-bottom: 1px solid var(--border-color);
  position: relative;
  gap: var(--spacing-4);
}

.topbar.system { 
  background: linear-gradient(90deg, var(--system-admin-bg) 0%, var(--bg-header) 50%); 
}

.topbar.admin { 
  background: linear-gradient(90deg, var(--tenant-admin-bg) 0%, var(--bg-header) 50%); 
}

/* Impersonation Banner */
/* Left Section */
.topbar-left { 
  display: flex; 
  align-items: center; 
  flex: 1;
  min-width: 0;
}

.search-bar {
  position: relative;
  display: flex;
  align-items: center;
  gap: var(--spacing-2);
  background: var(--bg-hover);
  border: 1px solid transparent;
  border-radius: var(--radius-lg);
  padding: var(--spacing-2) var(--spacing-3);
  width: 260px;
  max-width: 100%;
  transition: all var(--transition-fast);
}

.search-bar:focus-within,
.search-bar.expanded {
  background: var(--bg-card);
  border-color: var(--border-color);
  width: 320px;
  box-shadow: var(--shadow-sm);
}

.search-icon { 
  width: 16px; 
  height: 16px; 
  color: var(--text-muted); 
  flex-shrink: 0; 
}

.search-bar input {
  flex: 1;
  border: none;
  background: transparent;
  font-size: var(--text-sm);
  outline: none;
  min-width: 0;
  color: var(--text-primary);
}

.search-bar input::placeholder { 
  color: var(--text-muted); 
}

.search-shortcut {
  font-size: var(--text-xs);
  padding: var(--spacing-0-5) var(--spacing-1-5);
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  color: var(--text-secondary);
  font-family: var(--font-mono);
  flex-shrink: 0;
}

/* Center Section */
.topbar-center {
  display: flex;
  align-items: center;
  gap: var(--spacing-2);
  flex-shrink: 0;
}

/* Leave tenant scope: sits beside the selector so the way out is always visible */
.exit-scope {
  display: inline-flex;
  align-items: center;
  gap: var(--spacing-1);
  height: 32px;
  padding: 0 var(--spacing-2-5);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  background: var(--bg-card);
  color: var(--text-secondary);
  font-size: var(--text-xs);
  font-weight: var(--font-semibold);
  cursor: pointer;
  transition: background var(--transition-fast), color var(--transition-fast);
}

.exit-scope:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.exit-scope:focus-visible {
  outline: 2px solid var(--primary-color);
  outline-offset: 2px;
}

.exit-icon {
  width: 14px;
  height: 14px;
}

.tenant-selector {
  display: flex;
  align-items: center;
  gap: var(--spacing-2);
  padding: var(--spacing-1) var(--spacing-3) var(--spacing-1) var(--spacing-2);
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-lg);
  position: relative;
  min-width: 160px;
  transition: all var(--transition-fast);
}

.tenant-selector:hover {
  border-color: var(--border-hover);
}

/* The native select has no outline of its own, so the whole control shows focus */
.tenant-selector:focus-within {
  border-color: var(--primary-color);
  box-shadow: 0 0 0 3px var(--primary-light);
}

.tenant-badge {
  width: 28px;
  height: 28px;
  background: var(--tenant-admin-bg);
  border-radius: var(--radius-md);
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--tenant-admin-color);
  flex-shrink: 0;
}

.tenant-selector.system .tenant-badge { 
  background: var(--system-admin-bg); 
  color: var(--system-admin-color); 
}

.tenant-icon { 
  width: 14px; 
  height: 14px; 
}

.tenant-select {
  flex: 1;
  appearance: none;
  background: transparent;
  border: none;
  font-size: var(--text-sm);
  font-weight: var(--font-semibold);
  color: var(--text-primary);
  outline: none;
  cursor: pointer;
  padding-right: var(--spacing-5);
  min-width: 0;
}

.select-chevron {
  position: absolute;
  right: var(--spacing-2);
  width: 14px;
  height: 14px;
  color: var(--text-muted);
  pointer-events: none;
}

/* Right Section */
.topbar-right { 
  display: flex; 
  align-items: center; 
  gap: var(--spacing-3);
  flex-shrink: 0;
}

/* Quick Actions */
.quick-actions { 
  display: flex; 
  align-items: center; 
  gap: var(--spacing-0-5); 
}

.action-btn {
  width: 36px;
  height: 36px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: none;
  background: transparent;
  border-radius: var(--radius-md);
  cursor: pointer;
  color: var(--text-secondary);
  transition: all var(--transition-fast);
}

.action-btn:hover { 
  background: var(--bg-hover); 
  color: var(--text-primary); 
}

.action-btn:focus-visible {
  outline: 2px solid var(--primary-color);
  outline-offset: 2px;
}

.action-icon { 
  width: 18px; 
  height: 18px; 
}

/* Portal Links */
.portal-links { 
  display: flex; 
  gap: var(--spacing-0-5); 
  background: var(--bg-hover); 
  border-radius: var(--radius-lg); 
  padding: var(--spacing-0-5); 
}

.portal-btn {
  display: flex;
  align-items: center;
  gap: var(--spacing-1-5);
  padding: var(--spacing-1) var(--spacing-2);
  border: none;
  background: transparent;
  border-radius: var(--radius-md);
  cursor: pointer;
  color: var(--text-secondary);
  transition: all var(--transition-fast);
  font-size: var(--text-xs);
  font-weight: var(--font-medium);
}

.portal-btn:hover { 
  color: var(--text-primary); 
}

.portal-btn.active { 
  background: var(--bg-card); 
  color: var(--primary-color); 
  box-shadow: var(--shadow-sm); 
}

.portal-btn.system:hover { 
  color: var(--system-admin-color); 
}

.portal-btn.system.active { 
  color: var(--system-admin-color); 
}

.portal-btn.disabled { 
  opacity: 0.4; 
  cursor: not-allowed; 
}

.portal-icon { 
  width: 16px; 
  height: 16px; 
}

.portal-label {
  display: inline;
}

/* User Menu */
.user-menu {
  display: flex;
  align-items: center;
  gap: var(--spacing-2);
  padding: var(--spacing-1) var(--spacing-2);
  border-radius: var(--radius-lg);
  cursor: pointer;
  transition: all var(--transition-fast);
}

.user-menu:hover { 
  background: var(--bg-hover); 
}

.user-menu:focus-visible {
  outline: 2px solid var(--primary-color);
  outline-offset: 2px;
}

.user-avatar {
  width: 34px;
  height: 34px;
  background: linear-gradient(135deg, var(--primary-color), var(--secondary-color));
  color: white;
  border-radius: var(--radius-md);
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: var(--text-xs);
  font-weight: var(--font-bold);
  position: relative;
  flex-shrink: 0;
}

.user-avatar.large { 
  width: 48px; 
  height: 48px; 
  font-size: var(--text-base); 
  border-radius: var(--radius-lg); 
}

.status-indicator {
  position: absolute;
  bottom: -2px;
  right: -2px;
  width: 10px;
  height: 10px;
  border: 2px solid var(--bg-card);
  border-radius: var(--radius-full);
}

.status-indicator.online { 
  background: var(--status-good); 
}

.status-indicator.away { 
  background: var(--status-warn); 
}

.status-indicator.busy { 
  background: var(--status-bad); 
}

.user-info { 
  display: flex; 
  flex-direction: column; 
  min-width: 0; 
}

.user-name { 
  font-size: var(--text-sm); 
  font-weight: var(--font-semibold); 
  color: var(--text-primary); 
  line-height: var(--leading-tight);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.user-role { 
  font-size: var(--text-xs); 
  color: var(--text-muted); 
}

.menu-chevron { 
  width: 14px; 
  height: 14px; 
  color: var(--text-muted);
  transition: transform var(--transition-fast);
}

.menu-chevron.open {
  transform: rotate(180deg);
}

/* User Dropdown */
.user-dropdown {
  position: absolute;
  top: calc(100% + var(--spacing-2));
  right: 0;
  width: 280px;
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-xl);
  box-shadow: var(--shadow-xl);
  z-index: var(--z-dropdown);
  overflow: hidden;
}

.dropdown-header {
  display: flex;
  align-items: center;
  gap: var(--spacing-3);
  padding: var(--spacing-4);
  background: var(--bg-hover);
}

.dropdown-user-info { 
  display: flex; 
  flex-direction: column;
  min-width: 0;
}

.dropdown-user-info .name { 
  font-size: var(--text-sm); 
  font-weight: var(--font-semibold);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dropdown-user-info .email { 
  font-size: var(--text-xs); 
  color: var(--text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dropdown-divider { 
  height: 1px; 
  background: var(--border-color); 
}

.dropdown-item {
  display: flex;
  align-items: center;
  gap: var(--spacing-2-5);
  padding: var(--spacing-2-5) var(--spacing-4);
  font-size: var(--text-sm);
  color: var(--text-main);
  text-decoration: none;
  cursor: pointer;
  border: none;
  background: transparent;
  width: 100%;
  text-align: left;
  transition: background var(--transition-fast);
}

.dropdown-item:hover { 
  background: var(--bg-hover); 
}

.dropdown-item.logout { 
  color: var(--status-bad); 
}

.dropdown-icon { 
  width: 16px; 
  height: 16px; 
  flex-shrink: 0;
}

/* Dropdown Animation */
.dropdown-enter-active,
.dropdown-leave-active {
  transition: all var(--transition-fast);
}

.dropdown-enter-from,
.dropdown-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}

/* Search results */
.search-results {
  position: absolute;
  top: calc(100% + var(--spacing-1-5));
  left: 0;
  width: max(100%, 340px);
  margin: 0;
  padding: var(--spacing-1-5);
  list-style: none;
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-lg);
  z-index: var(--z-dropdown);
}

.search-result {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--spacing-3);
  padding: var(--spacing-2) var(--spacing-2-5);
  border-radius: var(--radius-md);
  cursor: pointer;
  font-size: var(--text-sm);
  color: var(--text-primary);
}

.search-result.active {
  background: var(--primary-subtle);
  color: var(--primary-text);
}

.result-group {
  font-size: var(--text-xs);
  color: var(--text-muted);
  white-space: nowrap;
}

.search-result.active .result-group {
  color: var(--primary-text);
}

.search-empty {
  padding: var(--spacing-2) var(--spacing-2-5);
  font-size: var(--text-sm);
  color: var(--text-secondary);
}

kbd {
  font-family: var(--font-mono);
  font-size: var(--text-xs);
  padding: 1px var(--spacing-1-5);
  border: 1px solid var(--border-color);
  border-bottom-width: 2px;
  border-radius: var(--radius-sm);
  background: var(--bg-card);
  color: var(--text-secondary);
}

/* User menu (a real button, so it opens from the keyboard) */
.user-menu-wrap {
  position: relative;
}

button.user-menu {
  border: none;
  background: transparent;
  font: inherit;
  color: inherit;
  text-align: left;
}

/* Keyboard shortcuts dialog */
.shortcut-list {
  margin: 0;
  padding: var(--spacing-2) var(--spacing-4) var(--spacing-4);
}

.shortcut-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: var(--spacing-4);
  padding: var(--spacing-2-5) 0;
  border-bottom: 1px solid var(--border-color);
  font-size: var(--text-sm);
}

.shortcut-row:last-child {
  border-bottom: none;
}

.shortcut-row dt {
  color: var(--text-secondary);
  white-space: nowrap;
}

.shortcut-row dd {
  margin: 0;
  color: var(--text-primary);
  text-align: right;
}

/* Mobile Responsiveness */
/* Below 1180px the avatar alone identifies the user, so search keeps its room */
@media (max-width: 1180px) {
  .user-info,
  .menu-chevron {
    display: none;
  }
}

@media (max-width: 1024px) {
  .topbar {
    padding: 0 var(--spacing-4);
    gap: var(--spacing-3);
  }

  /* the scope controls shrink before anything is pushed off the edge */
  .tenant-selector {
    min-width: 0;
    max-width: 180px;
  }

  .exit-scope span {
    display: none;
  }

  .search-bar {
    min-width: 44px;
  }

  .search-shortcut {
    display: none;
  }
  
  .search-bar {
    width: 200px;
  }
  
  .search-bar:focus-within,
  .search-bar.expanded {
    width: 240px;
  }
  
  .portal-label {
    display: none;
  }
  
  .portal-btn {
    padding: var(--spacing-1);
  }
}

@media (max-width: 768px) {
  .topbar {
    padding: 0 var(--spacing-3);
    gap: var(--spacing-2);
  }
  
  .search-bar {
    width: 140px;
    padding: var(--spacing-1-5) var(--spacing-2);
  }
  
  .search-bar:focus-within,
  .search-bar.expanded {
    width: 180px;
  }
  
  .search-shortcut { 
    display: none; 
  }
  
  .tenant-selector {
    min-width: 140px;
    padding: var(--spacing-1) var(--spacing-2) var(--spacing-1) var(--spacing-1);
  }
  
  .tenant-select { 
    font-size: var(--text-xs); 
  }
  
  .quick-actions .action-btn:not(:last-child) { 
    display: none; 
  }
  
  .user-info { 
    display: none; 
  }
  
  .menu-chevron { 
    display: none; 
  }
  
  .user-dropdown { 
    right: var(--spacing-2);
    width: 260px;
  }
}

@media (max-width: 480px) {
  .tenant-selector {
    min-width: 0;
    max-width: 150px;
  }

  .exit-scope span {
    display: none;
  }
  
  .search-bar { 
    display: none; 
  }
  
  .portal-links { 
    gap: var(--spacing-0-5);
  }
  
  .portal-btn {
    padding: var(--spacing-1);
  }
  
  /* the bell stays */
  .quick-actions .action-btn {
    display: none;
  }
  
  .user-menu {
    padding: var(--spacing-0-5);
  }
  
  .user-avatar {
    width: 32px;
    height: 32px;
  }
}

/* Help Modal */
.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: var(--z-modal, 1000);
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(0, 0, 0, 0.5);
  backdrop-filter: blur(4px);
  padding: var(--spacing-4);
}

.modal-card {
  background: var(--bg-card);
  border-radius: var(--radius-xl);
  box-shadow: var(--shadow-xl);
  width: 100%;
  max-width: 400px;
  overflow: hidden;
}

.modal-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: var(--spacing-4);
  border-bottom: 1px solid var(--border-color);
}

.modal-header h2 {
  margin: 0;
  font-size: var(--text-lg);
  font-weight: var(--font-bold);
  color: var(--text-primary);
}

.modal-close-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border: none;
  background: transparent;
  border-radius: var(--radius-md);
  color: var(--text-muted);
  cursor: pointer;
  transition: all var(--transition-fast);
}

.modal-close-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.modal-body {
  padding: var(--spacing-4);
}

/* Quick Add Panel */
.quickadd-overlay {
  position: fixed;
  inset: 0;
  z-index: var(--z-modal, 1000);
  background: rgba(0, 0, 0, 0.3);
}

.quickadd-panel {
  position: absolute;
  top: 60px;
  right: var(--spacing-4);
  width: 280px;
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-xl);
  box-shadow: var(--shadow-xl);
  overflow: hidden;
}

.quickadd-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: var(--spacing-3) var(--spacing-4);
  border-bottom: 1px solid var(--border-color);
}

.quickadd-header h2 {
  margin: 0;
  font-size: var(--text-sm);
  font-weight: var(--font-semibold);
  color: var(--text-primary);
}

.quickadd-list {
  padding: var(--spacing-2);
  display: flex;
  flex-direction: column;
  gap: var(--spacing-1);
}

.quickadd-item {
  display: flex;
  align-items: center;
  gap: var(--spacing-3);
  padding: var(--spacing-2-5) var(--spacing-3);
  border: none;
  background: transparent;
  border-radius: var(--radius-md);
  color: var(--text-primary);
  font-size: var(--text-sm);
  text-align: left;
  cursor: pointer;
  transition: all var(--transition-fast);
  width: 100%;
}

.quickadd-item:hover {
  background: var(--bg-hover);
}

.item-icon {
  width: 16px;
  height: 16px;
  color: var(--text-muted);
  flex-shrink: 0;
}

/* Modal Transitions */
.modal-enter-active,
.modal-leave-active {
  transition: all var(--transition-fast);
}

.modal-enter-from,
.modal-leave-to {
  opacity: 0;
}

.modal-enter-from .modal-card,
.modal-leave-to .modal-card {
  transform: scale(0.95);
}

/* Panel Transitions */
.panel-enter-active,
.panel-leave-active {
  transition: all var(--transition-fast);
}

.panel-enter-from,
.panel-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}
</style>
