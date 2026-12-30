<template>
  <aside class="sidebar" :class="{ collapsed: isCollapsed }">
    <!-- Brand Area -->
    <div class="brand-area">
      <div class="logo-box">
        <span class="logo-text">C</span>
      </div>
      <span class="brand-title" v-if="!isCollapsed">Callsign</span>
      <button 
        v-if="!isMobile"
        class="collapse-btn" 
        @click="$emit('toggle-collapse')"
        :title="isCollapsed ? 'Expand sidebar' : 'Collapse sidebar'"
        aria-label="Toggle sidebar collapse"
      >
        <ChevronLeftIcon v-if="!isCollapsed" class="icon-sm" />
        <ChevronRightIcon v-else class="icon-sm" />
      </button>
    </div>

    <!-- Mode Indicator -->
    <div class="mode-badge" :class="mode" v-if="!isCollapsed">
      <component :is="modeIcon" class="mode-icon" />
      <span>{{ modeLabel }}</span>
    </div>
    <div class="mode-badge-icon" :class="mode" v-else>
      <component :is="modeIcon" class="mode-icon" />
    </div>
    
    <!-- Navigation Menu -->
    <nav class="nav-menu" aria-label="Main navigation">
      <div v-for="(group, i) in groups" :key="group.title" class="nav-section">
        <template v-if="!isCollapsed">
          <button v-if="group.folds" type="button" class="nav-header fold" :aria-expanded="isOpen(group)" :aria-controls="`nav-group-${i}`" @click="toggle(group)">
            {{ group.title }}
            <ChevronRightIcon class="fold-icon" aria-hidden="true" />
          </button>
          <div v-else class="nav-header">{{ group.title }}</div>
        </template>
        <!-- Folded entries stay in the page: "Go to page" reads them from here -->
        <div v-show="isCollapsed || isOpen(group)" :id="`nav-group-${i}`">
          <router-link v-for="item in group.items" :key="item.to" :to="item.to" class="nav-item"
            :class="{ 'sub-item': item.sub, 'is-current': item === current }" :title="isCollapsed ? item.label : ''" :data-also="item.also">
            <component :is="item.icon" class="nav-icon" />
            <span class="nav-label">{{ item.label }}</span>
          </router-link>
        </div>
      </div>

      <div class="nav-spacer"></div>
      <div v-if="mode === 'admin' && !auth.permissions.isSystemAdmin() && (!groupName() || auth.state.user?.extension)" class="nav-section bottom">
        <router-link to="/" class="nav-item portal-link" :title="isCollapsed ? 'User Portal' : ''">
          <ArrowLeftIcon class="nav-icon" />
          <span class="nav-label">User Portal</span>
        </router-link>
      </div>
    </nav>
  </aside>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { isTenantAdminPath, isSystemPath, tenantFromPath } from '../../services/tenantContext'
import { useModules } from '../../services/modules'
import { useRoute } from 'vue-router'
import { useAuth } from '../../services/auth'
import { can, groupName } from '../../services/access'
import { SYSTEM_MENU, TENANT_MENU } from './menus'
import {
  LayoutDashboard, Phone, ArrowLeft as ArrowLeftIcon, ChevronLeft as ChevronLeftIcon, ChevronRight as ChevronRightIcon, ServerCog as ServerCogIcon
} from 'lucide-vue-next'

const props = defineProps({
  collapsed: {
    type: Boolean,
    default: false
  }
})

defineEmits(['navigated', 'toggle-collapse'])

const route = useRoute()
const auth = useAuth()

const isCollapsed = computed(() => props.collapsed)

// Hide pages for capability modules the tenant doesn't have (e.g. voicemail
// turned off). Reload when the page moves to another tenant.
const { isModuleEnabled, loadModules } = useModules()
watch(() => tenantFromPath(route.path), () => {
  if (!isSystemPath(route.path)) loadModules()
}, { immediate: true })

const isMobile = computed(() => window.innerWidth <= 768)

const mode = computed(() => {
  if (route.path.startsWith('/system')) return 'system'
  if (isTenantAdminPath(route.path)) return 'admin'
  return 'user'
})

const groups = computed(() => {
  if (mode.value === 'system') return SYSTEM_MENU
  if (mode.value !== 'admin') return []
  return TENANT_MENU
    .map((g) => ({ ...g, items: g.items.filter((i) => can(i.area) && (!i.module || isModuleEnabled(i.module))) }))
    .filter((g) => g.items.length)
})

// The entry of the page you are on. A record's page, such as
// /admin/extensions/12, belongs to the entry with the longest path before it.
const current = computed(() => {
  const path = route.path.replace(/^\/t\/\d+/, '').replace(/(.)\/$/, '$1')
  const isRoot = (i) => i.to === '/admin' || i.to === '/system'
  return groups.value.flatMap((g) => g.items)
    .filter((i) => path === i.to || (!isRoot(i) && path.startsWith(i.to + '/')))
    .sort((a, b) => b.to.length - a.to.length)[0]
})

// Which groups are open is kept in this browser. The group of the page you
// are on is open too, until you fold it or leave.
const STORE = 'menuGroups'
const saved = () => {
  try { return JSON.parse(localStorage.getItem(STORE)) || {} } catch { return {} }
}
const choices = ref(saved())
const foldedHere = ref('')
const holdsCurrent = (g) => g.items.includes(current.value)
const isOpen = (g) => !g.folds || (choices.value[g.title] ?? !!g.open) || (holdsCurrent(g) && foldedHere.value !== g.title)
function toggle(g) {
  const open = !isOpen(g)
  if (holdsCurrent(g)) foldedHere.value = open ? '' : g.title
  choices.value = { ...choices.value, [g.title]: open }
  localStorage.setItem(STORE, JSON.stringify(choices.value))
}
watch(() => route.path, () => { foldedHere.value = '' })

const modeLabel = computed(() => {
  if (mode.value === 'system') return 'System Admin'
  if (mode.value === 'admin') return 'Tenant Admin'
  return 'User Portal'
})

const modeIcon = computed(() => {
  if (mode.value === 'system') return ServerCogIcon
  if (mode.value === 'admin') return LayoutDashboard
  return Phone
})
</script>

<style scoped>
.sidebar {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: var(--bg-sidebar);
  border-right: 1px solid var(--border-color);
  width: 260px;
  transition: width var(--transition-slow);
  overflow: hidden;
}

.sidebar.collapsed {
  width: 64px;
}

.sidebar.collapsed .nav-label,
.sidebar.collapsed .nav-header,
.sidebar.collapsed .arrow-icon { 
  display: none; 
}

/* Brand Area */
.brand-area {
  height: var(--header-height);
  display: flex;
  align-items: center;
  padding: 0 var(--spacing-3);
  gap: var(--spacing-2-5);
  border-bottom: 1px solid var(--border-color);
  flex-shrink: 0;
}

.logo-box {
  width: 36px;
  height: 36px;
  min-width: 36px;
  background: linear-gradient(135deg, var(--primary-color), var(--secondary-color));
  color: white;
  border-radius: var(--radius-lg);
  display: flex;
  align-items: center;
  justify-content: center;
  font-weight: var(--font-bold);
  font-size: 18px;
  box-shadow: var(--shadow-sm);
}

.logo-text {
  color: #fff;
}

.brand-title {
  color: var(--text-primary);
  font-size: var(--text-lg);
  font-weight: var(--font-bold);
  letter-spacing: var(--tracking-tight);
  white-space: nowrap;
}

.collapse-btn {
  margin-left: auto;
  width: 28px;
  height: 28px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: none;
  background: var(--bg-hover);
  border-radius: var(--radius-md);
  cursor: pointer;
  color: var(--text-muted);
  flex-shrink: 0;
  transition: all var(--transition-fast);
}

.collapse-btn:hover { 
  background: var(--border-color); 
  color: var(--text-primary); 
}

.collapse-btn:focus-visible {
  outline: 2px solid var(--primary-color);
  outline-offset: 2px;
}

/* Mode Badge */
.mode-badge {
  display: flex;
  align-items: center;
  gap: var(--spacing-2);
  margin: var(--spacing-3);
  padding: var(--spacing-2) var(--spacing-3);
  border-radius: var(--radius-md);
  font-size: var(--text-xs);
  font-weight: var(--font-semibold);
  background: var(--bg-hover);
  color: var(--text-secondary);
  transition: all var(--transition-fast);
}

.mode-badge.user { 
  background: var(--user-portal-bg); 
  color: var(--user-portal-color); 
}

.mode-badge.admin { 
  background: var(--tenant-admin-bg); 
  color: var(--tenant-admin-color); 
}

.mode-badge.system { 
  background: var(--system-admin-bg); 
  color: var(--system-admin-color); 
}

.mode-icon { 
  width: 16px; 
  height: 16px; 
}

.mode-badge-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  margin: var(--spacing-3) auto;
  width: 36px;
  height: 36px;
  border-radius: var(--radius-lg);
  background: var(--bg-hover);
  color: var(--text-secondary);
}

.mode-badge-icon.user { background: var(--user-portal-bg); color: var(--user-portal-color); }
.mode-badge-icon.admin { background: var(--tenant-admin-bg); color: var(--tenant-admin-color); }
.mode-badge-icon.system { background: var(--system-admin-bg); color: var(--system-admin-color); }

/* Nav Menu */
.nav-menu {
  flex: 1;
  display: flex;
  flex-direction: column;
  padding: var(--spacing-2);
  overflow-y: auto;
  overflow-x: hidden;
  scrollbar-width: thin;
  scrollbar-color: var(--border-color) transparent;
}

.nav-menu::-webkit-scrollbar {
  width: 4px;
}

.nav-menu::-webkit-scrollbar-thumb {
  background: var(--border-color);
  border-radius: var(--radius-full);
}

.nav-section { 
  margin-bottom: var(--spacing-1); 
}

.nav-section.bottom { 
  margin-top: auto; 
  margin-bottom: 0; 
  padding-top: var(--spacing-2); 
  border-top: 1px solid var(--border-color); 
}

.nav-header {
  font-size: var(--text-xs);
  font-weight: var(--font-semibold);
  color: var(--text-muted);
  padding: var(--spacing-3) var(--spacing-3) var(--spacing-1-5);
  letter-spacing: var(--tracking-widest);
  text-transform: uppercase;
}

.nav-header.fold {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  min-height: 36px;
  padding: var(--spacing-1-5) var(--spacing-3);
  border: none;
  border-radius: var(--radius-md);
  background: none;
  text-align: left;
  cursor: pointer;
}

.nav-header.fold:hover { background: var(--bg-hover); color: var(--text-primary); }
.nav-header.fold:focus-visible, .nav-item:focus-visible { outline: 2px solid var(--primary-color); outline-offset: -2px; }
.fold-icon { width: 14px; height: 14px; flex-shrink: 0; transition: transform var(--transition-fast); }
.nav-header.fold[aria-expanded="true"] .fold-icon { transform: rotate(90deg); }

/* As icons only, groups are told apart by a line */
.sidebar.collapsed .nav-item.sub-item { padding-left: var(--spacing-3); }
.sidebar.collapsed .nav-section + .nav-section { padding-top: var(--spacing-1); border-top: 1px solid var(--border-color); }

.nav-item {
  display: flex;
  align-items: center;
  gap: var(--spacing-3);
  padding: var(--spacing-2) var(--spacing-3);
  color: var(--text-secondary);
  font-size: var(--text-sm);
  font-weight: var(--font-medium);
  border-radius: var(--radius-md);
  transition: all var(--transition-fast);
  text-decoration: none;
  white-space: nowrap;
  margin-bottom: var(--spacing-0-5);
}

.nav-item:hover {
  background-color: var(--bg-hover);
  color: var(--text-primary);
}

/* The page you are on, or on a record's page the list it belongs to */
.nav-item.is-current {
  background-color: var(--primary-subtle);
  color: var(--primary-color);
  font-weight: var(--font-semibold);
}

.nav-item.sub-item {
  padding-left: var(--spacing-8);
  font-size: var(--text-xs);
}

.nav-icon { 
  width: 18px; 
  height: 18px; 
  min-width: 18px; 
  stroke-width: 2px; 
}

.nav-label { 
  flex: 1; 
}

.portal-link {
  color: var(--text-muted);
  border: 1px dashed var(--border-color);
}

.portal-link:hover { 
  border-color: var(--primary-color); 
  color: var(--primary-color); 
}

.portal-link.system { 
  border-style: solid; 
  background: var(--bg-hover); 
}

.arrow-icon { 
  width: 14px; 
  height: 14px; 
  opacity: 0.5; 
}

.nav-spacer { 
  flex: 1; 
}

.icon-sm { 
  width: 16px; 
  height: 16px; 
}

/* Mobile Styles */
@media (max-width: 768px) {
  .sidebar {
    width: 280px;
  }
  
  .sidebar.collapsed {
    width: 280px;
  }
  
  .sidebar.collapsed .nav-label,
  .sidebar.collapsed .nav-header,
    .sidebar.collapsed .arrow-icon {
    display: block;
  }
  
  .mode-badge-icon {
    display: none;
  }
  
  .mode-badge {
    display: flex;
    margin: var(--spacing-3);
  }
  
  .nav-item {
    padding: var(--spacing-3);
  }
}

@media (max-width: 480px) {
  .sidebar {
    width: 100%;
    max-width: 320px;
  }
  
  .nav-item {
    padding: var(--spacing-3) var(--spacing-4);
  }
  
  .nav-item.sub-item {
    padding-left: var(--spacing-10);
  }
}
</style>
