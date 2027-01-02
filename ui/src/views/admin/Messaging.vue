<template>
  <div class="inbox">
    <!-- Conversations -->
    <aside class="inbox-side" aria-label="Conversations">
      <div class="side-head">
        <h2>Messaging</h2>
        <button class="btn btn-primary btn-sm" type="button" :disabled="!numbers.length" @click="openNew">
          <MessageSquarePlus class="icon-sm" aria-hidden="true" /> New
        </button>
      </div>

      <div class="side-tabs" role="tablist" aria-label="Show">
        <button v-for="t in tabs" :key="t.key" type="button" role="tab" class="side-tab" :class="{ active: tab === t.key }"
          :aria-selected="tab === t.key" @click="setTab(t.key)">{{ t.label }}</button>
      </div>

      <div class="side-filters">
        <label class="search-box">
          <Search class="search-icon" aria-hidden="true" />
          <input v-model="searchQuery" type="search" class="search-input" placeholder="Search" aria-label="Search conversations" />
        </label>
        <select v-if="numbers.length > 1" v-model="numberFilter" class="input-field side-number" aria-label="Number" @change="fetchConversations">
          <option value="">All numbers</option>
          <option v-for="n in numbers" :key="n.id" :value="n.number">{{ numberLabel(n) }}</option>
        </select>
      </div>

      <div class="conv-list">
        <p v-if="loadError" class="side-empty" role="alert">{{ loadError }}</p>
        <p v-else-if="loaded && !filteredConversations.length" class="side-empty">{{ emptyText }}</p>
        <button v-for="conv in filteredConversations" :key="conv.id" type="button" class="conv-item"
          :class="{ active: selectedConv?.id === conv.id, unread: conv.unread > 0 }" @click="selectConversation(conv)">
          <span class="conv-top">
            <span class="conv-name" :class="{ mono: !conv.contact_name }">{{ conv.contact_name || conv.remote_number }}</span>
            <span class="conv-time">{{ formatTime(conv.last_message_at) }}</span>
          </span>
          <span class="conv-preview">{{ conv.last_message || 'No messages yet' }}</span>
          <span class="conv-meta">
            <span v-if="numbers.length > 1" class="conv-num">{{ conv.shared ? 'Shared' : 'Personal' }} · <span class="mono">{{ conv.local_number }}</span></span>
            <span v-if="conv.assigned_name" class="conv-owner">{{ isMine(conv) ? 'You' : conv.assigned_name }}</span>
            <span v-if="conv.status === 'resolved'" class="conv-resolved">Resolved</span>
            <span v-if="conv.unread > 0" class="conv-unread" :aria-label="`${conv.unread} unread`">{{ conv.unread }}</span>
          </span>
        </button>
      </div>
    </aside>

    <!-- One conversation -->
    <section class="inbox-main" aria-live="polite">
      <template v-if="selectedConv">
        <header class="msg-header">
          <div class="msg-who">
            <h3 :class="{ mono: !selectedConv.contact_name }">{{ selectedConv.contact_name || selectedConv.remote_number }}</h3>
            <span class="msg-sub">
              <template v-if="selectedConv.contact_name"><span class="mono">{{ selectedConv.remote_number }}</span> · </template>
              {{ selectedConv.shared ? 'Shared inbox' : 'Personal number' }} · <span class="mono">{{ selectedConv.local_number }}</span>
              <template v-if="selectedConv.assigned_name"> · with {{ isMine(selectedConv) ? 'you' : selectedConv.assigned_name }}</template>
            </span>
          </div>
          <div class="msg-actions">
            <template v-if="selectedConv.shared">
              <select v-if="isAdmin" class="input-field msg-assign" :value="selectedConv.assigned_to ?? ''" aria-label="Assign to" :disabled="busy"
                @change="assign($event.target.value ? Number($event.target.value) : null)">
                <option value="">Nobody has it</option>
                <option v-for="e in assignable" :key="e.id" :value="e.id">{{ e.label }}</option>
              </select>
              <button v-else-if="!selectedConv.assigned_to && myExt" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="assign(myExt)">Claim</button>
              <button v-else-if="isMine(selectedConv)" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="assign(null)">Let go</button>
            </template>
            <button v-if="selectedConv.status === 'resolved'" type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="setStatus('open')">Reopen</button>
            <button v-else type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="setStatus('resolved')">
              <Check class="icon-xs" aria-hidden="true" /> Resolve
            </button>
          </div>
        </header>

        <div ref="bodyEl" class="msg-body" @scroll="onBodyScroll">
          <p v-if="!messages.length" class="msg-empty">No messages yet</p>
          <template v-for="msg in messages" :key="msg.id">
          <p v-if="msg.direction === 'note'" class="msg-note" role="note">{{ msg.body }}</p>
          <div v-else class="message" :class="msg.direction">
            <div v-if="msg.attachments.length" class="msg-media">
              <template v-for="a in msg.attachments" :key="a.id">
                <img v-if="a.isImage && media[a.id]" :src="media[a.id]" :alt="a.file_name || 'Picture'" class="msg-img" @load="keepBottom" />
                <video v-else-if="a.isVideo && media[a.id]" :src="media[a.id]" controls class="msg-img" @loadedmetadata="keepBottom"></video>
                <button v-else type="button" class="msg-file" @click="openAttachment(a)">
                  <Paperclip class="icon-xs" aria-hidden="true" /> {{ a.file_name || 'Attachment' }}
                </button>
              </template>
            </div>
            <div v-if="msg.body" class="bubble">{{ msg.body }}</div>
            <div class="timestamp">
              <template v-if="msg.direction === 'outgoing' && msg.sender">{{ msg.sender }} · </template>{{ msg.time }}
              <span v-if="msg.failed" class="msg-failed"> · Not sent</span>
            </div>
          </div>
          </template>
        </div>

        <div v-if="pending.length" class="msg-pending" aria-label="Attachments to send">
          <span v-for="(f, i) in pending" :key="i" class="msg-chip">
            {{ f.name }}
            <button type="button" class="msg-chip-x" :aria-label="`Remove ${f.name}`" @click="pending.splice(i, 1)"><X class="icon-xs" /></button>
          </span>
        </div>
        <form class="msg-footer" @submit.prevent="sendMessage">
          <input ref="fileInput" type="file" multiple hidden accept="image/*,video/*,audio/*,.vcf,.pdf" @change="pickFiles" />
          <button class="btn-icon" type="button" aria-label="Attach pictures or files" :disabled="sending" @click="fileInput?.click()"><Paperclip class="icon-sm" /></button>
          <ReplyPicker v-if="replies.length" :replies="replies" :name="orgName" :person="selectedConv.first_name || ''" :disabled="sending" @pick="insertReply" />
          <textarea ref="messageInput" v-model="newMessage" class="msg-input" rows="1" placeholder="Type a message" aria-label="Message" @keydown.enter.exact="enterSends"></textarea>
          <button class="btn btn-primary send-btn" type="submit" aria-label="Send" :disabled="sending || (!newMessage.trim() && !pending.length)"><Send class="icon-sm" /></button>
        </form>
      </template>
      <div v-else class="msg-none">
        <MessageSquare class="msg-none-icon" aria-hidden="true" />
        <p>{{ numbers.length ? 'Choose a conversation, or start a new one.' : 'No texting numbers you can use yet.' }}</p>
      </div>
    </section>

    <!-- New conversation -->
    <div v-if="newForm" class="modal-overlay" @click.self="newForm = null">
      <form class="modal cs-form new-modal" role="dialog" aria-modal="true" aria-labelledby="new-title" @submit.prevent="startConversation">
        <div class="modal-header"><h3 id="new-title" class="modal-title">New conversation</h3></div>
        <div class="modal-body">
          <label class="ff">
            <span class="ff-label">From</span>
            <select v-model="newForm.from" class="input-field">
              <option v-for="n in numbers" :key="n.id" :value="n.number">{{ numberLabel(n) }}</option>
            </select>
          </label>
          <label class="ff">
            <span class="ff-label">To</span>
            <input v-model="newForm.to" class="input-field mono" type="tel" inputmode="tel" autocomplete="off" :placeholder="locale.example" required />
          </label>
          <label class="ff">
            <span class="ff-label">Message</span>
            <textarea v-model="newForm.body" class="input-field" rows="3" required></textarea>
          </label>
          <p v-if="newError" class="ff-error" role="alert">{{ newError }}</p>
        </div>
        <div class="modal-footer">
          <button class="btn btn-secondary" type="button" @click="newForm = null">Cancel</button>
          <button class="btn btn-primary" type="submit" :disabled="sending">{{ sending ? 'Sending…' : 'Send' }}</button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup>
import { socketUrl } from '@/utils/socketUrl'
import { activeTenantId } from '@/services/tenantContext'
import { ref, computed, onMounted, onBeforeUnmount, inject, nextTick } from 'vue'
import { MessageSquarePlus, MessageSquare, Search, Paperclip, Send, X, Check } from 'lucide-vue-next'
import { messagingAPI, messagingNumbersAPI, extensionsAPI } from '../../services/api'
import { refreshUnread } from '../../services/unread'
import ReplyPicker from '../../components/messaging/ReplyPicker.vue'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast')
// Who the caller is to the inbox comes from the server (an extension
// login, an admin with or without an extension), with their numbers.
const isAdmin = ref(false)
const myExt = ref(null)

const tabs = [
  { key: 'open', label: 'Open' },
  { key: 'mine', label: 'Mine' },
  { key: 'unassigned', label: 'Unclaimed' },
  { key: 'resolved', label: 'Resolved' },
]
const tab = ref('open')
const conversations = ref([])
const loaded = ref(false)
const loadError = ref('')
const selectedConv = ref(null)
const messages = ref([])
const newMessage = ref('')
const messageInput = ref(null)
const replies = ref([])
const orgName = ref('')
const searchQuery = ref('')
const numberFilter = ref('')
const numbers = ref([])
const assignable = ref([])
const busy = ref(false)
const pending = ref([])
const sending = ref(false)
const fileInput = ref(null)
const bodyEl = ref(null)
const media = ref({}) // attachment id -> object URL
const newForm = ref(null)
const newError = ref('')
const MAX_FILES = 10

const errText = (e) => e.response?.data?.error || e.message || 'Unknown error'
const isMine = (c) => !!myExt.value && c.assigned_to === myExt.value
const numberLabel = (n) => [n.number, n.description, n.shared ? 'shared' : 'personal'].filter(Boolean).join(' · ')
const emptyText = computed(() => ({
  open: 'No open conversations.', mine: "You don't have any conversations.", unassigned: 'Nothing waiting to be claimed.', resolved: 'No resolved conversations.',
}[tab.value]))

const filteredConversations = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return conversations.value
  const digits = q.replace(/\D/g, '')
  return conversations.value.filter(c => `${c.contact_name || ''}\n${c.last_message || ''}`.toLowerCase().includes(q) ||
    (digits && (c.remote_number || '').replace(/\D/g, '').includes(digits)))
})

const formatTime = (ts) => {
  if (!ts) return ''
  const dt = new Date(ts)
  const diffMin = Math.round((Date.now() - dt) / 60000)
  if (diffMin < 1) return 'now'
  if (diffMin < 60) return `${diffMin}m`
  if (diffMin < 1440) return `${Math.round(diffMin / 60)}h`
  return dt.toLocaleDateString([], { month: 'short', day: 'numeric' })
}

const tabParams = () => ({
  open: { status: 'open' }, mine: { assigned: 'me' }, unassigned: { status: 'open', assigned: 'none' }, resolved: { status: 'resolved' },
}[tab.value])

const fetchConversations = async () => {
  try {
    const params = { ...tabParams() }
    if (numberFilter.value) params.number = numberFilter.value
    const res = await messagingAPI.listConversations(params)
    conversations.value = Array.isArray(res.data) ? res.data : []
    loadError.value = ''
    if (selectedConv.value) {
      const fresh = conversations.value.find(c => c.id === selectedConv.value.id)
      if (fresh) selectedConv.value = { ...selectedConv.value, ...fresh, unread: 0 }
    }
  } catch (err) {
    loadError.value = `Couldn't load conversations: ${errText(err)}`
  } finally {
    loaded.value = true
  }
}

const setTab = (key) => { tab.value = key; fetchConversations() }

// Who an admin can give a conversation to: the number's members (or,
// with none, any extension).
const loadAssignable = async (conv) => {
  assignable.value = []
  if (!isAdmin.value || !conv?.shared) return
  try {
    const dest = numbers.value.find(n => n.number === conv.local_number)
    const [exts, members] = await Promise.all([
      extensionsAPI.list().then(r => Array.isArray(r.data) ? r.data : (r.data?.extensions || [])),
      dest ? messagingNumbersAPI.listAssignments(dest.id).then(r => r.data || []) : Promise.resolve([]),
    ])
    const ids = new Set(members.map(m => m.extension_id))
    assignable.value = exts.filter(e => !ids.size || ids.has(e.id)).map(e => ({
      id: e.id, label: [e.extension, e.effective_caller_id_name || e.display_name].filter(Boolean).join(' · '),
    }))
  } catch { /* the picker stays empty */ }
}

const toAttachments = (list) => (list || []).map(a => ({
  ...a,
  isImage: (a.content_type || '').startsWith('image/') && a.content_type !== 'image/svg+xml',
  isVideo: (a.content_type || '').startsWith('video/'),
}))

// Attachments need the sign-in, so they're fetched and shown as blobs.
const loadMedia = async (list) => {
  for (const a of list) {
    if ((a.isImage || a.isVideo) && !media.value[a.id]) {
      try {
        const res = await messagingAPI.attachment(a.id)
        media.value = { ...media.value, [a.id]: URL.createObjectURL(res.data) }
      } catch { a.isImage = a.isVideo = false }
    }
  }
}

const openAttachment = async (a) => {
  try {
    const res = await messagingAPI.attachment(a.id)
    const url = URL.createObjectURL(res.data)
    const link = document.createElement('a')
    link.href = url
    link.download = a.file_name || 'attachment'
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 30000)
  } catch (err) {
    toast?.error(errText(err), "Couldn't open the attachment")
  }
}

// Pictures load after the scroll to the newest message: keep following
// the bottom unless the person has scrolled up.
let atBottom = true
const onBodyScroll = () => {
  const el = bodyEl.value
  if (el) atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 40
}
const keepBottom = () => {
  if (atBottom && bodyEl.value) bodyEl.value.scrollTop = bodyEl.value.scrollHeight
}

const loadMessages = async (conv) => {
  const res = await messagingAPI.getConversation(conv.id)
  if (selectedConv.value?.id !== conv.id) return
  if (res.data?.thread) selectedConv.value = { ...res.data.thread, unread: 0 }
  messages.value = (res.data?.messages || []).map(m => ({
    id: m.id,
    body: m.body || '',
    attachments: toAttachments(m.attachments),
    failed: m.status === 'failed',
    sender: m.sender_name || '',
    direction: m.direction === 'note' ? 'note' : m.direction === 'outbound' ? 'outgoing' : 'incoming',
    time: new Date(m.created_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
  }))
  const row = conversations.value.find(c => c.id === conv.id)
  if (row) row.unread = 0
  refreshUnread()
  loadMedia(messages.value.flatMap(m => m.attachments))
  await nextTick()
  atBottom = true
  keepBottom()
}

const selectConversation = async (conv) => {
  selectedConv.value = { ...conv }
  messages.value = []
  pending.value = []
  loadAssignable(conv)
  try {
    await loadMessages(conv)
  } catch (err) {
    toast?.error(errText(err), "Couldn't load the conversation")
  }
}

const assign = async (extensionId) => {
  busy.value = true
  try {
    const res = await messagingAPI.assign(selectedConv.value.id, { extension_id: extensionId })
    selectedConv.value = { ...selectedConv.value, ...res.data }
    await fetchConversations()
  } catch (err) {
    toast?.error(errText(err), "Couldn't change who has it")
  } finally {
    busy.value = false
  }
}

const setStatus = async (status) => {
  busy.value = true
  try {
    const res = await messagingAPI.setStatus(selectedConv.value.id, { status })
    refreshUnread()
    selectedConv.value = { ...selectedConv.value, ...res.data }
    await fetchConversations()
  } catch (err) {
    toast?.error(errText(err), status === 'resolved' ? "Couldn't resolve it" : "Couldn't reopen it")
  } finally {
    busy.value = false
  }
}

const pickFiles = (e) => {
  const files = Array.from(e.target.files || [])
  e.target.value = ''
  if (pending.value.length + files.length > MAX_FILES) toast?.error(`Attach up to ${MAX_FILES} files`, 'Too many files')
  pending.value = pending.value.concat(files).slice(0, MAX_FILES)
}

// A reply goes after what's already written, to change before sending.
const insertReply = (text) => {
  const had = newMessage.value.trimEnd()
  newMessage.value = had ? `${had} ${text}` : text
  nextTick(() => messageInput.value?.focus())
}
// Enter sends; with Shift, or while picking a character, it doesn't.
const enterSends = (e) => {
  if (e.isComposing) return
  e.preventDefault()
  sendMessage()
}

const sendMessage = async () => {
  const body = newMessage.value.trim()
  if ((!body && !pending.value.length) || !selectedConv.value || sending.value) return
  sending.value = true
  try {
    if (pending.value.length) {
      const form = new FormData()
      form.append('thread_id', selectedConv.value.id)
      form.append('body', body)
      pending.value.forEach(f => form.append('media', f, f.name))
      await messagingAPI.sendWithMedia(form)
    } else {
      await messagingAPI.sendMessage({ thread_id: selectedConv.value.id, body })
    }
    newMessage.value = ''
    pending.value = []
    await loadMessages(selectedConv.value)
    fetchConversations()
  } catch (err) {
    toast?.error(errText(err), "Couldn't send")
  } finally {
    sending.value = false
  }
}

const openNew = () => {
  newError.value = ''
  const from = (numberFilter.value && numbers.value.find(n => n.number === numberFilter.value)) || numbers.value[0]
  newForm.value = { from: from?.number || '', to: '', body: '' }
}

const startConversation = async () => {
  const f = newForm.value
  if (!f.to.trim() || !f.body.trim()) { newError.value = 'Enter the number to text and the message'; return }
  sending.value = true
  newError.value = ''
  try {
    const res = await messagingAPI.sendMessage({ from: f.from, to: f.to, body: f.body.trim() })
    newForm.value = null
    tab.value = 'open'
    await fetchConversations()
    const conv = conversations.value.find(c => c.id === res.data?.thread_id)
    if (conv) selectConversation(conv)
  } catch (err) {
    newError.value = errText(err)
  } finally {
    sending.value = false
  }
}

// Live updates: the notifications socket sends inbox events to the
// tenant's admins and the number's members.
let ws = null
let retry = 0
let retryTimer = null
let refreshTimer = null
let closed = false
const refreshSoon = (threadId) => {
  clearTimeout(refreshTimer)
  refreshTimer = setTimeout(() => {
    fetchConversations()
    refreshUnread()
    if (threadId && selectedConv.value?.id === threadId) loadMessages(selectedConv.value).catch(() => {})
  }, 300)
}
const connect = () => {
  const token = localStorage.getItem('token')
  if (!token || closed) return
  ws = new WebSocket(socketUrl('/ws/notifications', { tenant: activeTenantId() || '' }))
  ws.onopen = () => { retry = 0; ws.send(JSON.stringify({ type: 'auth', token })) }
  ws.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data)
      if (typeof msg.type === 'string' && msg.type.startsWith('inbox_')) refreshSoon(msg.data?.thread_id)
    } catch { /* not ours */ }
  }
  ws.onclose = () => {
    ws = null
    if (!closed && retry < 8) retryTimer = setTimeout(connect, 1000 * 2 ** retry++)
  }
}

onMounted(async () => {
  try {
    // The API client unwraps {data}; who the caller is comes in _meta.
    const res = await messagingAPI.myNumbers()
    numbers.value = Array.isArray(res.data) ? res.data : []
    isAdmin.value = !!res._meta?.admin
    myExt.value = res._meta?.extension_id || null
  } catch { numbers.value = [] }
  messagingAPI.replies().then((r) => {
    replies.value = r.data || []
    orgName.value = r._meta?.name || ''
  }).catch(() => { /* none to pick from */ })
  await fetchConversations()
  connect()
})

onBeforeUnmount(() => {
  closed = true
  clearTimeout(retryTimer)
  clearTimeout(refreshTimer)
  if (ws) ws.close(1000)
  Object.values(media.value).forEach(u => URL.revokeObjectURL(u))
})
</script>

<style scoped>
.mono { font-family: var(--font-mono); }
.inbox {
  display: flex;
  height: calc(100vh - 80px);
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  overflow: hidden;
}

/* Conversations */
.inbox-side { width: 340px; flex-shrink: 0; border-right: 1px solid var(--border-color); display: flex; flex-direction: column; }
.side-head { display: flex; align-items: center; justify-content: space-between; padding: 16px 16px 12px; }
.side-head h2 { margin: 0; font-size: 18px; font-weight: 700; color: var(--text-primary); }
.side-head .btn { display: inline-flex; align-items: center; gap: 6px; }
.side-tabs { display: flex; gap: 2px; padding: 0 12px; border-bottom: 1px solid var(--border-color); }
.side-tab {
  border: 0; background: none; padding: 8px 10px; font-size: 13px; color: var(--text-muted); cursor: pointer;
  border-bottom: 2px solid transparent; margin-bottom: -1px;
}
.side-tab:hover { color: var(--text-primary); }
.side-tab.active { color: var(--text-primary); font-weight: 600; border-bottom-color: var(--primary-color); }
.side-filters { display: flex; flex-direction: column; gap: 8px; padding: 12px 16px; }
.side-filters .search-box { flex: none; max-width: none; }
.side-number { font-size: 13px; }
.side-empty { padding: 24px 16px; text-align: center; color: var(--text-muted); font-size: 13px; margin: 0; }

.conv-list { flex: 1; overflow-y: auto; }
.conv-item {
  display: flex; flex-direction: column; gap: 3px; width: 100%; text-align: left;
  padding: 11px 16px; border: 0; border-bottom: 1px solid var(--border-color); 
  background: none; cursor: pointer; font: inherit; color: inherit; transition: background var(--transition-fast);
}
.conv-item:hover { background: var(--bg-app); }
.conv-item.active { background: var(--primary-subtle); }
.conv-top { display: flex; justify-content: space-between; align-items: baseline; gap: 8px; }
.conv-name { font-size: var(--text-sm); color: var(--text-primary); }
.conv-item.unread .conv-name, .conv-item.unread .conv-preview { font-weight: 600; color: var(--text-primary); }
.conv-time { font-size: 11px; color: var(--text-muted); flex-shrink: 0; }
.conv-preview { font-size: 12px; color: var(--text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.conv-meta { display: flex; align-items: center; gap: 8px; font-size: 11px; color: var(--text-muted); min-height: 16px; }
.conv-num { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.conv-owner { padding: 1px 6px; border-radius: 999px; background: var(--bg-app); color: var(--text-secondary, var(--text-muted)); }
.conv-resolved { color: var(--text-muted); }
.conv-unread {
  margin-left: auto; min-width: 18px; height: 18px; padding: 0 5px; border-radius: 999px;
  background: var(--primary-color); color: #fff; font-size: 11px; font-weight: 600; display: inline-flex; align-items: center; justify-content: center;
}

/* One conversation */
.inbox-main { flex: 1; display: flex; flex-direction: column; min-width: 0; }
.msg-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 14px 18px; border-bottom: 1px solid var(--border-color); }
.msg-who { min-width: 0; }
.msg-who h3 { margin: 0; font-size: 16px; color: var(--text-primary); }
.msg-sub { font-size: 12px; color: var(--text-muted); }
.msg-actions { display: flex; align-items: center; gap: 8px; flex-shrink: 0; }
.msg-actions .btn { display: inline-flex; align-items: center; gap: 4px; }
.msg-assign { font-size: 13px; max-width: 200px; }

.msg-body { flex: 1; overflow-y: auto; padding: 20px; display: flex; flex-direction: column; gap: 14px; background: var(--bg-app); }
.msg-empty { margin: auto; color: var(--text-muted); }
.msg-note {
  align-self: center; max-width: 80%; margin: 0; padding: 6px 12px; border-radius: var(--radius-sm);
  background: var(--bg-card); border: 1px dashed var(--border-color); color: var(--text-muted); font-size: 12px; text-align: center;
}
.message { display: flex; flex-direction: column; max-width: 62%; }
.message.incoming { align-self: flex-start; }
.message.outgoing { align-self: flex-end; align-items: flex-end; }
.bubble { padding: 9px 13px; border-radius: 14px; font-size: var(--text-sm); line-height: 1.45; white-space: pre-wrap; overflow-wrap: anywhere; }
.message.incoming .bubble { background: var(--bg-card); border: 1px solid var(--border-color); color: var(--text-primary); border-bottom-left-radius: 4px; }
.message.outgoing .bubble { background: var(--primary-color); color: #fff; border-bottom-right-radius: 4px; }
.timestamp { font-size: 11px; color: var(--text-muted); margin-top: 4px; }
.msg-failed { color: var(--danger-color, #b42318); font-weight: 600; }
.msg-media { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 4px; }
.msg-img { max-width: 240px; max-height: 240px; border-radius: var(--radius-md); display: block; }
.msg-file { display: inline-flex; align-items: center; gap: 6px; padding: 6px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); color: var(--text-primary); font-size: 13px; cursor: pointer; }

.msg-pending { display: flex; flex-wrap: wrap; gap: 6px; padding: 8px 16px 0; }
.msg-chip { display: inline-flex; align-items: center; gap: 4px; padding: 3px 4px 3px 10px; border-radius: 999px; background: var(--bg-app); font-size: 12px; }
.msg-chip-x { display: inline-flex; border: 0; background: none; padding: 2px; cursor: pointer; color: var(--text-muted); }
.msg-footer { display: flex; align-items: center; gap: 8px; padding: 12px 16px; border-top: 1px solid var(--border-color); }
.msg-input { flex: 1; min-width: 0; max-height: 160px; resize: none; field-sizing: content; font-family: inherit; line-height: 1.4; padding: 9px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); background: var(--bg-card); color: var(--text-primary); }
.send-btn { display: inline-flex; align-items: center; justify-content: center; padding: 8px 12px; }

.msg-none { flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; color: var(--text-muted); }
.msg-none-icon { width: 32px; height: 32px; opacity: 0.5; }
.new-modal { width: min(440px, 92vw); }
.new-modal textarea { resize: vertical; }

@media (max-width: 760px) {
  .inbox { flex-direction: column; height: auto; min-height: calc(100vh - 80px); }
  .inbox-side { width: 100%; border-right: 0; border-bottom: 1px solid var(--border-color); max-height: 45vh; }
  .message { max-width: 85%; }
  .msg-header { flex-wrap: wrap; }
  .msg-who { flex: 1 0 100%; }
}
</style>
