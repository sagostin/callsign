<template>
  <div class="messaging-container">
    <!-- Conversation Sidebar -->
    <div class="conv-sidebar">
      <div class="sidebar-header">
        <h2>Messages</h2>
        <button class="btn-icon circle"><MessageSquarePlus class="icon-sm" /></button>
      </div>
      <div class="search-box">
        <Search class="icon-xs muted" />
        <input type="text" placeholder="Search..." class="search-input" v-model="searchQuery">
      </div>
      
      <div class="conv-list">
        <div v-if="filteredConversations.length === 0" class="empty-text" style="padding:16px;text-align:center;color:var(--text-muted);font-size:13px">No conversations</div>
        <div 
          v-for="conv in filteredConversations" :key="conv.id"
          class="conv-item" 
          :class="{ active: selectedConv?.id === conv.id, unread: conv.unread }"
          @click="selectConversation(conv)"
        >
          <div class="avatar-sm">{{ conv.initials }}</div>
          <div class="conv-info">
            <div class="conv-top">
              <span class="name">{{ conv.name }}</span>
              <span class="time">{{ conv.lastTime }}</span>
            </div>
            <div class="conv-preview">{{ conv.preview }}</div>
          </div>
          <div class="unread-dot" v-if="conv.unread"></div>
        </div>
      </div>
    </div>

    <!-- Active Conversation -->
    <div class="conv-main">
      <template v-if="selectedConv">
        <div class="msg-header">
          <div class="user-details">
            <h3>{{ selectedConv.name }}</h3>
            <span class="status-indicator">{{ selectedConv.shared ? 'Shared inbox' : 'Personal number' }} · <span class="mono">{{ selectedConv.local }}</span></span>
          </div>
          <div class="header-actions">
             <button class="btn-icon"><Phone class="icon-sm" /></button>
             <button class="btn-icon"><MoreVertical class="icon-sm" /></button>
          </div>
        </div>

        <div class="msg-body">
          <div v-for="msg in messages" :key="msg.id" class="message" :class="msg.direction">
            <div v-if="msg.attachments.length" class="msg-media">
              <template v-for="a in msg.attachments" :key="a.id">
                <img v-if="a.isImage && media[a.id]" :src="media[a.id]" :alt="a.file_name || 'Picture'" class="msg-img" />
                <video v-else-if="a.isVideo && media[a.id]" :src="media[a.id]" controls class="msg-img"></video>
                <button v-else type="button" class="msg-file" @click="openAttachment(a)">
                  <Paperclip class="icon-xs" aria-hidden="true" /> {{ a.file_name || 'Attachment' }}
                </button>
              </template>
            </div>
            <div v-if="msg.body" class="bubble">{{ msg.body }}</div>
            <div class="timestamp">{{ msg.time }}<span v-if="msg.failed" class="msg-failed"> · Not sent</span></div>
          </div>
          <div v-if="messages.length === 0" class="empty-text" style="text-align:center;color:var(--text-muted);padding:40px">No messages yet</div>
        </div>

        <div v-if="pending.length" class="msg-pending" aria-label="Attachments to send">
          <span v-for="(f, i) in pending" :key="i" class="msg-chip">
            {{ f.name }}
            <button type="button" class="msg-chip-x" :aria-label="`Remove ${f.name}`" @click="pending.splice(i, 1)"><X class="icon-xs" /></button>
          </span>
        </div>
        <div class="msg-footer">
          <input ref="fileInput" type="file" multiple hidden accept="image/*,video/*,audio/*,.vcf,.pdf" @change="pickFiles" />
          <button class="btn-icon" type="button" aria-label="Attach pictures or files" :disabled="sending" @click="fileInput?.click()"><Paperclip class="icon-sm" /></button>
          <input type="text" class="msg-input" placeholder="Type a message..." aria-label="Message" v-model="newMessage" @keydown.enter="sendMessage">
          <button class="btn-primary send-btn" type="button" aria-label="Send" :disabled="sending" @click="sendMessage"><Send class="icon-sm" /></button>
        </div>
      </template>
      <div v-else class="msg-body" style="display:flex;align-items:center;justify-content:center;color:var(--text-muted)">
        <p>Select a conversation to start messaging</p>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { MessageSquarePlus, Search, Phone, MoreVertical, Paperclip, Send, X } from 'lucide-vue-next'
import { messagingAPI } from '../../services/api'

const toast = inject('toast')
const conversations = ref([])
const selectedConv = ref(null)
const messages = ref([])
const newMessage = ref('')
const searchQuery = ref('')
const pending = ref([])
const sending = ref(false)
const fileInput = ref(null)
const media = ref({}) // attachment id -> object URL
const MAX_FILES = 10

const pickFiles = (e) => {
  const files = Array.from(e.target.files || [])
  e.target.value = ''
  if (pending.value.length + files.length > MAX_FILES) {
    toast?.error(`Attach up to ${MAX_FILES} files`, 'Too many files')
  }
  pending.value = pending.value.concat(files).slice(0, MAX_FILES)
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
      } catch { /* shown as a file to open */ a.isImage = a.isVideo = false }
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
    toast?.error(err.response?.data?.error || err.message, "Couldn't open the attachment")
  }
}

const filteredConversations = computed(() => {
  if (!searchQuery.value) return conversations.value
  const q = searchQuery.value.toLowerCase()
  return conversations.value.filter(c => c.name.toLowerCase().includes(q) || c.preview.toLowerCase().includes(q))
})

const formatTime = (ts) => {
  if (!ts) return ''
  const dt = new Date(ts)
  const diffMin = Math.round((Date.now() - dt) / 60000)
  if (diffMin < 60) return `${diffMin}m`
  if (diffMin < 1440) return `${Math.round(diffMin / 60)}h`
  return 'Yesterday'
}

const fetchConversations = async () => {
  try {
    const res = await messagingAPI.listConversations()
    const data = Array.isArray(res.data) ? res.data : []
    conversations.value = data.map(c => ({
      id: c.id,
      name: c.remote_number || 'Unknown',
      initials: (c.remote_number || '?').replace(/\D/g, '').slice(-2) || '?',
      preview: c.last_message || '',
      lastTime: formatTime(c.last_message_at),
      local: c.local_number,
      shared: c.shared,
      unread: false,
    }))
  } catch (err) {
    console.error('Failed to load conversations:', err)
    conversations.value = []
  }
}

const selectConversation = async (conv) => {
  selectedConv.value = conv
  try {
    const res = await messagingAPI.getConversation(conv.id)
    const data = res.data?.messages || []
    messages.value = data.map(m => ({
      id: m.id,
      body: m.body || '',
      attachments: toAttachments(m.attachments),
      failed: m.status === 'failed',
      direction: m.direction === 'outbound' ? 'outgoing' : 'incoming',
      time: new Date(m.created_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
    }))
    loadMedia(messages.value.flatMap(m => m.attachments))
  } catch (err) {
    console.error('Failed to load messages:', err)
    messages.value = []
  }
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
    await selectConversation(selectedConv.value)
  } catch (err) {
    toast?.error(err.response?.data?.error || err.message, 'Failed to send message')
  } finally {
    sending.value = false
  }
}

onMounted(fetchConversations)
</script>

<style scoped>
.mono { font-family: var(--font-mono); }
.messaging-container {
  display: flex;
  height: calc(100vh - 80px); /* Adjust for margins */
  background: white;
  border-radius: var(--radius-md);
  border: 1px solid var(--border-color);
  overflow: hidden;
}

.conv-sidebar {
  width: 320px;
  border-right: 1px solid var(--border-color);
  display: flex;
  flex-direction: column;
}

.sidebar-header {
  padding: 16px;
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.sidebar-header h2 { font-size: 18px; font-weight: 700; color: var(--text-primary); }

.search-box {
  margin: 0 16px 16px;
  background: var(--bg-app);
  padding: 8px 12px;
  border-radius: var(--radius-sm);
  display: flex;
  align-items: center;
  gap: 8px;
}
.search-input {
  border: none;
  background: transparent;
  width: 100%;
  font-size: var(--text-sm);
  outline: none;
}

.conv-list {
  flex: 1;
  overflow-y: auto;
}

.conv-item {
  padding: 12px 16px;
  display: flex;
  gap: 12px;
  cursor: pointer;
  border-bottom: 1px solid var(--border-color);
  position: relative;
  transition: background var(--transition-fast);
}

.conv-item:hover { background: var(--bg-app); }
.conv-item.active { background: #F0F6FF; border-left: 3px solid var(--primary-color); }

.avatar-sm {
  width: 40px;
  height: 40px;
  border-radius: 50%;
  background: #E2E8F0;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
  font-weight: 700;
  color: #475569;
}

.conv-info { flex: 1; }

.conv-top {
  display: flex;
  justify-content: space-between;
  margin-bottom: 4px;
}

.name { font-weight: 600; font-size: var(--text-sm); color: var(--text-primary); }
.time { font-size: 11px; color: var(--text-muted); }

.conv-preview {
  font-size: 12px;
  color: var(--text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 180px;
}

.msg-media { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 4px; }
.msg-img { max-width: 240px; max-height: 240px; border-radius: var(--radius-md); display: block; }
.msg-file { display: inline-flex; align-items: center; gap: 6px; padding: 6px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); color: var(--text-primary); font-size: 13px; cursor: pointer; }
.msg-failed { color: var(--danger-color, #b42318); }
.msg-pending { display: flex; flex-wrap: wrap; gap: 6px; padding: 8px 16px 0; }
.msg-chip { display: inline-flex; align-items: center; gap: 4px; padding: 3px 4px 3px 10px; border-radius: 999px; background: var(--bg-hover, #f2f4f7); font-size: 12px; }
.msg-chip-x { display: inline-flex; border: 0; background: none; padding: 2px; cursor: pointer; color: var(--text-muted); }
.unread-dot {
  position: absolute;
  right: 16px;
  top: 50%;
  width: 8px;
  height: 8px;
  background: var(--primary-color);
  border-radius: 50%;
}

/* MAIN CHAT AREA */
.conv-main {
  flex: 1;
  display: flex;
  flex-direction: column;
}

.msg-header {
  padding: 16px;
  border-bottom: 1px solid var(--border-color);
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.user-details h3 { font-size: 16px; font-weight: 700; color: var(--text-primary); }
.status-indicator { font-size: 11px; color: var(--status-good); font-weight: 600; }

.header-actions { display: flex; gap: 8px; }

.btn-icon {
  background: none;
  border: none;
  cursor: pointer;
  padding: 8px;
  border-radius: var(--radius-sm);
  color: var(--text-muted);
}
.btn-icon:hover { background: var(--bg-app); color: var(--text-primary); }
.btn-icon.circle { border-radius: 50%; background: var(--primary-light); color: var(--primary-color); }

.msg-body {
  flex: 1;
  padding: 20px;
  background: #F8FAFC;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.message { display: flex; flex-direction: column; max-width: 60%; }
.message.incoming { align-self: flex-start; }
.message.outgoing { align-self: flex-end; align-items: flex-end; }

.bubble {
  padding: 10px 16px;
  border-radius: 12px;
  font-size: var(--text-sm);
  line-height: 1.4;
}

.message.incoming .bubble {
  background: white;
  border: 1px solid var(--border-color);
  border-bottom-left-radius: 2px;
  color: var(--text-main);
}

.message.outgoing .bubble {
  background: var(--primary-color);
  color: white;
  border-bottom-right-radius: 2px;
}

.timestamp { font-size: 10px; color: var(--text-muted); margin-top: 4px; padding: 0 4px; }

.msg-footer {
  padding: 16px;
  border-top: 1px solid var(--border-color);
  display: flex;
  gap: 12px;
  align-items: center;
}

.msg-input {
  flex: 1;
  border: 1px solid var(--border-color);
  padding: 10px 16px;
  border-radius: 24px;
  font-size: var(--text-sm);
  outline: none;
}
.msg-input:focus { border-color: var(--primary-color); }

.send-btn {
  width: 40px; 
  height: 40px; 
  border-radius: 50%; 
  display: flex; 
  align-items: center; 
  justify-content: center;
  background: var(--primary-color);
  border: none;
  color: white;
  cursor: pointer;
}

.icon-sm { width: 18px; height: 18px; }
.icon-xs { width: 14px; height: 14px; }
.muted { color: var(--text-muted); }
</style>
