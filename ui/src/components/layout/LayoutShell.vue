<template>
  <div 
    class="app-layout" 
    :class="{ 
      'mobile-nav-open': isMobileOpen,
      'sidebar-collapsed': isCollapsed && !isMobile
    }"
  >
    <a class="skip-link" href="#main-content">Skip to content</a>

    <!-- Mobile Menu Toggle -->
    <button 
      class="mobile-toggle" 
      @click="isMobileOpen = !isMobileOpen"
      aria-label="Toggle navigation menu"
      :aria-expanded="isMobileOpen"
    >
      <MenuIcon v-if="!isMobileOpen" :size="20" />
      <XIcon v-else :size="20" />
    </button>

    <!-- Sidebar -->
    <aside class="layout-sidebar">
      <Sidebar 
        :collapsed="isCollapsed && !isMobile" 
        @navigated="handleNavigated"
        @toggle-collapse="isCollapsed = !isCollapsed"
      />
    </aside>

    <!-- Top Bar -->
    <header class="layout-topbar">
      <TopBar />
    </header>

    <!-- Mobile Overlay -->
    <div 
      v-if="isMobileOpen" 
      class="mobile-overlay" 
      @click="isMobileOpen = false"
      aria-hidden="true"
    ></div>

    <!-- Main Content -->
    <main id="main-content" class="layout-content" tabindex="-1">
      <!-- Keyed on the tenant so every view reloads its data when the tab switches tenant -->
      <router-view :key="route.params.tenantId || 'system'" />
    </main>
  </div>
</template>

<script setup>
import { ref, watch, nextTick, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { useAuth } from '../../services/auth'
import Sidebar from './Sidebar.vue'
import TopBar from './TopBar.vue'
import { Menu as MenuIcon, X as XIcon } from 'lucide-vue-next'

// Mobile menu state
const isMobileOpen = ref(false)
const isCollapsed = ref(localStorage.getItem('sidebarCollapsed') === '1')
watch(isCollapsed, v => localStorage.setItem('sidebarCollapsed', v ? '1' : '0'))
const isMobile = ref(false)

// Check if viewport is mobile
const checkMobile = () => {
  isMobile.value = window.innerWidth <= 768
  if (!isMobile.value) {
    isMobileOpen.value = false
  }
}

// Handle navigation - close mobile menu
const handleNavigated = () => {
  if (isMobile.value) {
    isMobileOpen.value = false
  }
}

// Close the drawer after navigating, and give the tab a title naming the page
// (every tab used to read "callsign-ui"). Views render their own <h1>, so read it
// once the new view is on screen.
const route = useRoute()
const setTitle = () => {
  const h = document.querySelector('#main-content h1') || document.querySelector('#main-content h2')
  const page = h?.textContent?.trim()
  document.title = page ? `${page} · CallSign` : 'CallSign'
}
// Keep the shared auth state on the tenant in the URL.
const auth = useAuth()
watch(() => route.params.tenantId, id => auth.setCurrentTenant(id || null), { immediate: true })

watch(() => route.fullPath, async () => {
  handleNavigated()
  await nextTick()
  setTitle()
  // async views and data-driven headings settle a moment later
  setTimeout(setTitle, 400)
}, { immediate: true })

// Handle resize
let resizeObserver = null

onMounted(() => {
  checkMobile()
  
  // Use ResizeObserver if available, otherwise fallback to resize event
  if (window.ResizeObserver) {
    resizeObserver = new ResizeObserver(() => {
      checkMobile()
    })
    resizeObserver.observe(document.documentElement)
  } else {
    window.addEventListener('resize', checkMobile)
  }

  // Close mobile menu on escape key
  const handleEscape = (e) => {
    if (e.key === 'Escape' && isMobileOpen.value) {
      isMobileOpen.value = false
    }
  }
  document.addEventListener('keydown', handleEscape)

  // Restore cleanup
  onUnmounted(() => {
    if (resizeObserver) {
      resizeObserver.disconnect()
    } else {
      window.removeEventListener('resize', checkMobile)
    }
    document.removeEventListener('keydown', handleEscape)
  })
})
</script>

<style scoped>
.skip-link {
  position: fixed;
  top: var(--spacing-2);
  left: var(--spacing-2);
  z-index: calc(var(--z-modal) + 1);
  padding: var(--spacing-2) var(--spacing-3);
  border-radius: var(--radius-md);
  background: var(--primary-color);
  color: var(--text-on-primary);
  font-weight: var(--font-semibold);
  transform: translateY(-200%);
}

.skip-link:focus {
  transform: none;
}

.layout-content:focus {
  outline: none;
}

/* Ensure smooth scrolling */
.layout-content {
  scroll-behavior: smooth;
}

/* Focus visible styles for accessibility */
.mobile-toggle:focus-visible {
  outline: 2px solid var(--primary-color);
  outline-offset: 2px;
}
</style>
