<template>
  <div class="user-layout" @click="closeDropdowns">
    <aside class="mini-sidebar">
      <div class="brand-mark">C</div>
      <nav class="user-nav">
        <router-link v-if="isModuleEnabled('softphone')" to="/dialer" class="nav-icon" title="Dialer">
          <Phone class="icon" />
        </router-link>
        <router-link v-if="hasTexting && isModuleEnabled('texting')" to="/messages" class="nav-icon" title="Messages" :aria-label="withUnread('Messages', unread.messages)">
          <MessageSquare class="icon" />
          <span v-if="unread.messages" class="nav-badge" aria-hidden="true">{{ badgeText(unread.messages) }}</span>
        </router-link>
        
        <router-link v-if="isModuleEnabled('voicemail')" to="/voicemail" class="nav-icon" title="Voicemail" :aria-label="withUnread('Voicemail', unread.voicemail)">
          <Voicemail class="icon" />
          <span v-if="unread.voicemail" class="nav-badge" aria-hidden="true">{{ badgeText(unread.voicemail) }}</span>
        </router-link>

        <router-link v-if="isModuleEnabled('conference')" to="/conferences" class="nav-icon" title="Conferences">
          <UsersRound class="icon" />
        </router-link>

        <router-link v-if="isModuleEnabled('fax')" to="/fax" class="nav-icon" title="My Faxes">
          <Printer class="icon" />
        </router-link>

        <router-link to="/contacts" class="nav-icon" title="Contacts">
          <Users class="icon" />
        </router-link>

        <router-link v-if="isModuleEnabled('recording')" to="/recordings" class="nav-icon" title="My Recordings">
          <MicIcon class="icon" />
        </router-link>

        <router-link to="/history" class="nav-icon" title="Call History">
          <Clock class="icon" />
        </router-link>

        <router-link to="/settings" class="nav-icon" title="Settings">
          <SettingsIcon class="icon" />
        </router-link>
      </nav>
      <div class="bottom-actions">
        <!-- PROFILE DROPDOWN TRIGGER -->
        <div class="user-avatar-container" @click.stop="toggleProfileMenu">
            <div class="user-avatar">{{ userInitials }}</div>
            <div v-if="showProfileMenu" class="dropdown-menu profile-menu">
                <div class="menu-header">
                    <div class="user-name">{{ userName }}</div>
                    <div class="user-ext">{{ userExtLabel }}</div>
                </div>
                <div class="menu-divider"></div>
                <router-link to="/settings" class="menu-item" @click="showProfileMenu = false">
                    <User class="icon-xs" /> Profile
                </router-link>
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
        
        <!-- STATUS SELECTOR -->
        <div class="status-container" @click.stop="toggleStatusMenu">
             <div class="status-pill" :class="currentStatus">
                <div class="status-dot"></div>
                <span class="status-text">{{ statusLabel }}</span>
                <ChevronDown class="icon-xs chevron" />
             </div>
             
             <div v-if="showStatusMenu" class="dropdown-menu status-menu">
                 <div class="menu-section-header">Set Status</div>
                 <div class="menu-item" @click="setStatus('available')" :class="{ active: currentStatus === 'available' }">
                     <div class="dot available"></div> Available
                     <CheckIcon v-if="currentStatus === 'available'" class="check-icon" />
                 </div>
                 <div class="menu-item" @click="setStatus('away')" :class="{ active: currentStatus === 'away' }">
                     <div class="dot away"></div> Away
                     <CheckIcon v-if="currentStatus === 'away'" class="check-icon" />
                 </div>
                 <div class="menu-item" @click="setStatus('dnd')" :class="{ active: currentStatus === 'dnd' }">
                     <div class="dot dnd"></div> Do Not Disturb
                     <CheckIcon v-if="currentStatus === 'dnd'" class="check-icon" />
                 </div>
                 <div class="menu-divider"></div>
                 <div class="menu-section-header">Custom Status</div>
                 <div class="custom-status-input">
                   <input v-model="customStatusText" placeholder="What's your status?" @keyup.enter="setCustomStatus">
                   <button class="custom-status-btn" @click="setCustomStatus" :disabled="!customStatusText">Set</button>
                 </div>
                 <div class="preset-statuses">
                   <button class="preset-btn" @click="setPresetStatus('In a meeting')">🗓️ In a meeting</button>
                   <button class="preset-btn" @click="setPresetStatus('On a call')">📞 On a call</button>
                   <button class="preset-btn" @click="setPresetStatus('Be right back')">⏰ Be right back</button>
                   <button class="preset-btn" @click="setPresetStatus('Out sick')">🤒 Out sick</button>
                   <button class="preset-btn" @click="setPresetStatus('Working remotely')">🏠 Working remotely</button>
                 </div>
                 <div v-if="currentStatus === 'custom'" class="clear-status">
                   <button class="btn-link" @click="clearCustomStatus">Clear custom status</button>
                 </div>
             </div>
        </div>

        <div class="search-bar">
          <Search class="icon-sm" />
          <input type="text" placeholder="Search contacts or dial..." />
        </div>
        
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
      <div class="content-body">
        <router-view></router-view>
      </div>
    </main>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { useAuth } from '../services/auth'
import { queuesAPI, messagingAPI } from '../services/api'
import { useModules } from '../services/modules'
import { unread, watchUnread, badgeText } from '../services/unread'
import { 
  Phone, MessageSquare, Users, UsersRound, Clock, Search, Headphones, 
  ChevronDown, Voicemail, User, Settings as SettingsIcon, LogOut, Printer, 
  Mic as MicIcon, Check as CheckIcon
} from 'lucide-vue-next'

const router = useRouter()
const auth = useAuth()

// The unread badges on Messages and Voicemail
watchUnread()
const withUnread = (label, n) => (n ? `${label}, ${n} unread` : label)

// --- STATUS LOGIC ---
const showStatusMenu = ref(false)
const currentStatus = ref('available') // available, away, dnd, custom
const customStatusText = ref('')

const statusLabel = computed(() => {
    switch(currentStatus.value) {
        case 'available': return 'Available'
        case 'away': return 'Away'
        case 'dnd': return 'Do Not Disturb'
        case 'custom': return customStatusText.value || 'Custom Status'
        default: return 'Available'
    }
})

const toggleStatusMenu = () => {
    showStatusMenu.value = !showStatusMenu.value
    showProfileMenu.value = false
    showQueueMenu.value = false
}

const setStatus = (status) => {
    currentStatus.value = status
    showStatusMenu.value = false
}

const setPresetStatus = (text) => {
    customStatusText.value = text
    currentStatus.value = 'custom'
    showStatusMenu.value = false
}

const setCustomStatus = () => {
    if (customStatusText.value) {
        currentStatus.value = 'custom'
        showStatusMenu.value = false
    }
}

const clearCustomStatus = () => {
    customStatusText.value = ''
    currentStatus.value = 'available'
}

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

onMounted(() => {
  loadModules()
  loadQueues()
  loadTexting()
})

const closeDropdowns = () => {
    showStatusMenu.value = false
    showProfileMenu.value = false
    showQueueMenu.value = false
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
  width: 64px;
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

.user-nav { display: flex; flex-direction: column; gap: 8px; flex: 1; }

.nav-icon {
  position: relative;
  width: 40px; height: 40px; display: flex; align-items: center; justify-content: center;
  border-radius: 8px; color: var(--text-muted); transition: all var(--transition-fast);
}
.nav-badge {
  position: absolute; top: 2px; right: 0; min-width: 16px; padding: 0 4px;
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
  font-size: 12px; font-weight: 700; color: white; cursor: pointer;
}

.main-content { flex: 1; display: flex; flex-direction: column; overflow: hidden; }

.user-header {
  height: 60px; background: white; border-bottom: 1px solid var(--border-color);
  display: flex; align-items: center; justify-content: space-between; padding: 0 24px;
}

/* STATUS SELECTOR */
.status-container { position: relative; }

.status-pill {
  display: flex; align-items: center; gap: 8px; padding: 8px 14px;
  border-radius: 99px; background: white; border: 1px solid var(--border-color);
  font-size: 13px; font-weight: 500; cursor: pointer; transition: all 0.2s;
}
.status-pill:hover { background: var(--bg-app); border-color: var(--primary-color); }

.status-dot { width: 8px; height: 8px; border-radius: 50%; }
.status-pill.available .status-dot { background: #22c55e; }
.status-pill.away .status-dot { background: #f59e0b; }
.status-pill.dnd .status-dot { background: #ef4444; }
.status-pill.custom .status-dot { background: #8b5cf6; }
.status-text { max-width: 120px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.chevron { color: var(--text-muted); }

.status-menu { width: 280px; }

.menu-section-header { font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); padding: 8px 12px 4px; }

.menu-item.active { background: var(--primary-light); }
.check-icon { width: 14px; height: 14px; color: var(--primary-color); margin-left: auto; }

.custom-status-input { display: flex; gap: 8px; padding: 8px 12px; }
.custom-status-input input { 
  flex: 1; padding: 8px 10px; border: 1px solid var(--border-color); 
  border-radius: 6px; font-size: 12px; 
}
.custom-status-btn { 
  padding: 8px 12px; background: var(--primary-color); color: white; 
  border: none; border-radius: 6px; font-size: 11px; font-weight: 600; cursor: pointer; 
}
.custom-status-btn:disabled { opacity: 0.5; cursor: not-allowed; }

.preset-statuses { display: flex; flex-wrap: wrap; gap: 6px; padding: 4px 12px 12px; }
.preset-btn { 
  padding: 5px 10px; background: var(--bg-app); border: 1px solid var(--border-color); 
  border-radius: 20px; font-size: 11px; cursor: pointer; 
}
.preset-btn:hover { border-color: var(--primary-color); background: var(--primary-light); }

.clear-status { padding: 8px 12px; text-align: center; }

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

.dot { width: 8px; height: 8px; border-radius: 50%; flex-shrink: 0; }
.dot.available { background: #22c55e; }
.dot.away { background: #f59e0b; }
.dot.dnd { background: #ef4444; }
.dot.custom { background: #8b5cf6; }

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
.search-bar {
  display: flex; align-items: center; gap: 8px; background: var(--bg-app);
  padding: 8px 16px; border-radius: 20px; width: 300px;
}
.search-bar input { border: none; background: transparent; outline: none; width: 100%; font-size: var(--text-sm); }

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
    background: transparent; border: none; font: inherit; width: 100%; text-align: left;
}
.menu-item:hover { background: var(--bg-app); }

.icon { width: 24px; height: 24px; }
.icon-sm { width: 16px; height: 16px; color: var(--text-muted); }
.icon-xs { width: 14px; height: 14px; color: var(--text-main); }
.text-bad { color: var(--status-bad); }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; cursor: pointer; font-weight: 500; }
</style>
