<template>
  <div class="user-layout" @click="closeDropdowns">
    <aside class="mini-sidebar">
      <div class="brand-mark">C</div>
      <nav class="user-nav" aria-label="Main">
        <router-link v-for="(item, i) in navItems" :key="item.to" :to="item.to" class="nav-icon" :class="{ 'in-more': i >= 4 }"
          :aria-label="withUnread(item.label, item.unread)">
          <component :is="item.icon" class="icon" aria-hidden="true" />
          <span class="nav-text" aria-hidden="true">{{ item.label }}</span>
          <span v-if="item.unread" class="nav-badge" aria-hidden="true">{{ badgeText(item.unread) }}</span>
        </router-link>
        <!-- On a phone the bar at the bottom has four pages, and this has the rest -->
        <div class="more-nav" @click.stop @keydown.esc="showMore = false">
          <button type="button" class="nav-icon" :class="{ 'router-link-active': moreHasPage }" :aria-expanded="showMore" @click="toggleMore">
            <MoreIcon class="icon" aria-hidden="true" />
            <span class="nav-text">More</span>
            <span v-if="moreUnread" class="nav-badge" aria-hidden="true">{{ badgeText(moreUnread) }}</span>
          </button>
          <div v-if="showMore" class="dropdown-menu more-menu">
            <div class="menu-header">
              <div class="user-name">{{ userName }}</div>
              <div class="user-ext">{{ userExtLabel }}</div>
            </div>
            <div class="menu-divider"></div>
            <router-link v-for="item in navItems.slice(4)" :key="item.to" :to="item.to" class="menu-item" @click="showMore = false">
              <component :is="item.icon" class="icon-xs" aria-hidden="true" /> {{ withUnread(item.label, item.unread) }}
            </router-link>
            <div class="menu-divider"></div>
            <button type="button" class="menu-item text-bad" @click="logout"><LogOut class="icon-xs" aria-hidden="true" /> Log Out</button>
          </div>
        </div>
      </nav>
      <div class="bottom-actions">
        <!-- PROFILE DROPDOWN TRIGGER -->
        <div class="user-avatar-container" @click.stop="toggleProfileMenu">
            <button type="button" class="user-avatar" :aria-label="`${userName}: your account`" :aria-expanded="showProfileMenu">{{ userInitials }}</button>
            <div v-if="showProfileMenu" class="dropdown-menu profile-menu">
                <div class="menu-header">
                    <div class="user-name">{{ userName }}</div>
                    <div class="user-ext">{{ userExtLabel }}</div>
                </div>
                <div class="menu-divider"></div>
                <router-link to="/settings" class="menu-item" @click="showProfileMenu = false">
                    <SettingsIcon class="icon-xs" /> Settings
                </router-link>
                <div class="menu-divider"></div>
                <button class="menu-item text-bad" @click="logout">
                    <LogOut class="icon-xs" /> Log Out
                </button>
            </div>
        </div>
      </div>
    </aside>

    <main class="main-content">
      <header class="user-header">
        
        <StatusPicker v-model:open="showStatusMenu" />

        <!-- QUEUE LOGIN DROPDOWN -->
        <div class="queue-login-container" @click.stop="toggleQueueMenu">
           <button class="queue-trigger" :class="{ 'has-active': queuesLoggedIn }">
             <Headphones class="queue-icon" />
             <span class="queue-label">
               <template v-if="myQueues.length === 0">Queues</template>
               <template v-else>{{ myQueues.length }} Queue{{ myQueues.length > 1 ? 's' : '' }}</template>
             </span>
             <span class="queue-status-dot available" v-if="queuesLoggedIn"></span>
             <ChevronDown class="icon-xs" />
           </button>

           <div v-if="showQueueMenu" class="dropdown-menu queue-menu">
             <div class="queue-list-section">
               <div class="section-header">Your Queues</div>
               <div class="queue-list" v-if="myQueues.length">
                 <div
                   class="queue-item"
                   v-for="queue in myQueues"
                   :key="queue.id"
                   :class="{ active: queue.status !== 'Logged Out' }"
                 >
                   <div class="queue-info">
                     <span class="queue-name">{{ queue.name }}</span>
                     <span class="queue-stats">{{ queue.status }}</span>
                   </div>
                 </div>
               </div>
               <p class="queue-hint" v-if="myQueues.length">Dial *22 from your phone to log in or out.</p>
               <p class="queue-hint" v-else>You aren't in any queue. An administrator can add you.</p>
             </div>
           </div>
        </div>
      </header>
      <CallBar />
      <div class="content-body">
        <router-view></router-view>
      </div>
    </main>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuth } from '../services/auth'
import { queuesAPI, messagingAPI } from '../services/api'
import { useModules } from '../services/modules'
import StatusPicker from '../components/portal/StatusPicker.vue'
import CallBar from '../components/portal/CallBar.vue'
import { startPhone, stopPhone } from '../services/phone'
import { unread, watchUnread, badgeText } from '../services/unread'
import { 
  Phone, MessageSquare, BookUser, UsersRound, Clock, Headphones,
  ChevronDown, Voicemail, Settings as SettingsIcon, LogOut, Printer,
  Mic as MicIcon, Ellipsis as MoreIcon
} from 'lucide-vue-next'

const router = useRouter()
const route = useRoute()
const auth = useAuth()

// The unread badges on Messages and Voicemail
watchUnread()
const withUnread = (label, n) => (n ? `${label}, ${n} unread` : label)

// --- STATUS LOGIC ---
const showStatusMenu = ref(false)
watch(showStatusMenu, (open) => {
    if (open) showProfileMenu.value = showQueueMenu.value = showMore.value = false
})

// --- PROFILE LOGIC ---
const showProfileMenu = ref(false)

const userName = computed(() => auth.state.user?.name || auth.state.user?.username || 'User')
const userInitials = computed(() => {
    const name = userName.value
    return name.split(' ').map(n => n[0]).join('').substring(0, 2).toUpperCase()
})
const userExtLabel = computed(() => {
    const ext = auth.state.user?.extension
    return ext ? `Ext. ${ext}` : (auth.state.user?.email || '')
})

const toggleProfileMenu = () => {
    showProfileMenu.value = !showProfileMenu.value
    showStatusMenu.value = false
    showQueueMenu.value = false
}

const logout = async () => {
    showProfileMenu.value = false
    await auth.logout()
    router.push('/login')
}

// --- QUEUE LOGIN LOGIC ---
const showQueueMenu = ref(false)
const queues = ref([])

const loadQueues = async () => {
    try {
        const response = await queuesAPI.list()
        queues.value = response.data || []
    } catch (err) {
        console.error('Failed to load queues:', err)
    }
}

// The queues this extension is an agent of. Admins choose who is in a
// queue; the agent logs in and out from their phone.
const myQueues = computed(() => {
    const ext = auth.state.user?.extension
    if (!ext) return []
    return queues.value.flatMap(q => {
        const mine = (q.agents || []).find(a => a.agent_name?.split('@')[0] === ext)
        return mine ? [{ id: q.id, name: q.name, status: mine.status || 'Logged Out' }] : []
    })
})
const queuesLoggedIn = computed(() => myQueues.value.some(q => q.status !== 'Logged Out'))

const toggleQueueMenu = () => {
    showQueueMenu.value = !showQueueMenu.value
    showStatusMenu.value = false
    showProfileMenu.value = false
    if (showQueueMenu.value) {
        loadQueues()
    }
}

const { isModuleEnabled, loadModules } = useModules()

// Messages shows for those with a texting number to work.
const hasTexting = ref(false)
const loadTexting = async () => {
  try {
    const res = await messagingAPI.myNumbers()
    hasTexting.value = Array.isArray(res.data) && res.data.length > 0
  } catch { hasTexting.value = false }
}

// The pages, most used first: a phone shows the first four and has the rest
// under More.
const navItems = computed(() => [
  { to: '/dialer', label: 'Phone', icon: Phone, module: 'softphone' },
  { to: '/messages', label: 'Messages', icon: MessageSquare, module: 'texting', hide: !hasTexting.value, unread: unread.messages },
  { to: '/voicemail', label: 'Voicemail', icon: Voicemail, module: 'voicemail', unread: unread.voicemail },
  { to: '/contacts', label: 'Contacts', icon: BookUser },
  { to: '/history', label: 'History', icon: Clock },
  { to: '/conferences', label: 'Conferences', icon: UsersRound, module: 'conference' },
  { to: '/fax', label: 'Fax', icon: Printer, module: 'fax' },
  { to: '/recordings', label: 'Recordings', icon: MicIcon, module: 'recording' },
  { to: '/settings', label: 'Settings', icon: SettingsIcon },
].filter((i) => !i.hide && (!i.module || isModuleEnabled(i.module))))
const moreHasPage = computed(() => navItems.value.slice(4).some((i) => route.path.startsWith(i.to)))
const moreUnread = computed(() => navItems.value.slice(4).reduce((n, i) => n + (i.unread || 0), 0))
const showMore = ref(false)
const toggleMore = () => {
  const open = !showMore.value
  closeDropdowns()
  showMore.value = open
}

const toast = inject('toast')
let left = false
onMounted(async () => {
  loadQueues()
  loadTexting()
  await loadModules()
  if (!left && isModuleEnabled('softphone')) startPhone(router, toast)
})
onUnmounted(() => {
  left = true
  stopPhone()
})

const closeDropdowns = () => {
    showStatusMenu.value = false
    showProfileMenu.value = false
    showQueueMenu.value = false
    showMore.value = false
}
</script>

<style scoped>
.user-layout {
  display: flex;
  height: 100vh;
  width: 100vw;
  background: var(--bg-app);
}

.mini-sidebar {
  width: 80px;
  flex-shrink: 0;
  background: white;
  border-right: 1px solid var(--border-color);
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 16px 0;
  z-index: 20;
}

.brand-mark {
  width: 32px; height: 32px; background: var(--primary-color);
  color: white; border-radius: 6px; display: flex; align-items: center;
  justify-content: center; font-weight: bold; margin-bottom: 32px;
}

.user-nav { display: flex; flex-direction: column; gap: 4px; flex: 1; min-height: 0; overflow-y: auto; }

.nav-icon {
  position: relative;
  width: 68px; height: 50px; flex-shrink: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px;
  border: none; background: none; font-family: inherit; cursor: pointer; text-decoration: none;
  border-radius: 8px; color: var(--text-muted); transition: all var(--transition-fast);
}
.nav-text { font-size: 11px; font-weight: 500; line-height: 1.2; }
.more-nav { display: none; }
.nav-badge {
  position: absolute; top: 3px; right: 12px; min-width: 16px; padding: 0 4px;
  border-radius: 8px; background: var(--status-bad); color: white;
  font-size: 10px; font-weight: 700; line-height: 16px; text-align: center; pointer-events: none;
}
.nav-icon:hover { background: var(--bg-app); color: var(--text-primary); }
.nav-icon.router-link-active { background: var(--primary-light); color: var(--primary-color); }

.bottom-actions { margin-top: auto; position: relative; }

.user-avatar-container { position: relative; }
.user-avatar {
  width: 36px; height: 36px; background: linear-gradient(135deg, var(--primary-color), #818cf8); border-radius: 50%;
  display: flex; align-items: center; justify-content: center;
  font-size: 12px; font-weight: 700; color: white; cursor: pointer; border: none;
}

.main-content { flex: 1; display: flex; flex-direction: column; overflow: hidden; }

.user-header {
  height: 60px; background: white; border-bottom: 1px solid var(--border-color);
  display: flex; align-items: center; justify-content: space-between; padding: 0 24px;
}

/* QUEUE LOGIN */
.queue-login-container { position: relative; }

.queue-trigger {
  display: flex; align-items: center; gap: 8px;
  background: white; border: 1px solid var(--border-color);
  padding: 8px 14px; border-radius: 8px;
  font-size: 13px; font-weight: 600; color: var(--text-primary);
  cursor: pointer; transition: all 0.2s;
}
.queue-trigger:hover { background: var(--bg-app); border-color: var(--primary-color); }
.queue-trigger.has-active { border-color: #22c55e; background: #f0fdf4; }

.queue-icon { width: 16px; height: 16px; color: var(--text-muted); }
.queue-trigger.has-active .queue-icon { color: #22c55e; }

.queue-status-dot { width: 8px; height: 8px; border-radius: 50%; }
.queue-status-dot.available { background: #22c55e; }

.dropdown-menu.queue-menu { width: 320px; right: 0; left: auto; }

.queue-list-section { padding: 12px; }
.section-header { font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); margin-bottom: 10px; }

.queue-list { display: flex; flex-direction: column; gap: 6px; }

.queue-item {
  display: flex; align-items: center; justify-content: space-between;
  padding: 10px 12px; border: 1px solid var(--border-color); border-radius: 8px;
}
.queue-item.active { background: #f0fdf4; border-color: #22c55e; }

.queue-info { display: flex; flex-direction: column; }
.queue-name { font-size: 13px; font-weight: 600; }
.queue-stats { display: flex; gap: 10px; font-size: 11px; color: var(--text-muted); }
.queue-hint { margin: 10px 0 0; font-size: 12px; color: var(--text-muted); }

/* SEARCH BAR */
.content-body { flex: 1; padding: 24px; overflow-y: auto; }

/* DROPDOWN COMMON */
.dropdown-menu {
    position: absolute; top: calc(100% + 8px); left: 0;
    width: 200px; background: white; border: 1px solid var(--border-color);
    border-radius: var(--radius-md); box-shadow: var(--shadow-md);
    padding: 6px; z-index: 100;
}
.profile-menu { bottom: 10px; left: 100%; top: auto; margin-left: 10px; width: 220px; }

.menu-header { padding: 8px 10px; }
.user-name { font-weight: 600; font-size: 14px; }
.user-ext { font-size: 11px; color: var(--text-muted); }

.menu-divider { height: 1px; background: var(--border-color); margin: 6px 0; }

.menu-item {
    display: flex; align-items: center; gap: 10px;
    padding: 8px 10px; font-size: 13px; color: var(--text-main);
    border-radius: var(--radius-sm); cursor: pointer; text-decoration: none;
    background: transparent; border: none; font-family: inherit; width: 100%; text-align: left;
}
.menu-item:hover { background: var(--bg-app); }

.icon { width: 20px; height: 20px; }
.icon-sm { width: 16px; height: 16px; color: var(--text-muted); }
.icon-xs { width: 14px; height: 14px; color: var(--text-main); }
.text-bad { color: var(--status-bad); }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; cursor: pointer; font-weight: 500; }

@media (max-width: 768px) {
  .user-layout { flex-direction: column-reverse; height: 100dvh; }
  .main-content { min-height: 0; }
  .mini-sidebar {
    width: 100%; padding: 4px 4px calc(4px + env(safe-area-inset-bottom));
    border-right: none; border-top: 1px solid var(--border-color);
  }
  .brand-mark, .bottom-actions, .nav-icon.in-more { display: none; }
  .user-nav { flex-direction: row; width: 100%; gap: 0; overflow: visible; }
  .nav-icon { flex: 1 1 0; width: auto; min-width: 0; }
  .nav-badge { right: calc(50% - 20px); }
  .more-nav { display: flex; flex: 1 1 0; position: relative; }
  .more-menu { top: auto; bottom: calc(100% + 8px); left: auto; right: 0; width: 220px; }
  .more-menu .menu-item { padding: 11px 10px; font-size: 14px; }
  .user-header { height: 56px; padding: 0 16px; }
  .content-body { padding: 16px; }
}
</style>
