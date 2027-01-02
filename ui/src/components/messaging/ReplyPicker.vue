<template>
  <div ref="root" class="rp" @keydown.esc.stop="close" @focusout="leave">
    <button ref="opener" class="btn-icon" type="button" aria-label="Ready-made replies" title="Ready-made replies" aria-haspopup="dialog" :aria-expanded="open" :disabled="disabled" @click="toggle">
      <MessageSquareText class="icon-sm" />
    </button>
    <div v-if="open" class="rp-pop" role="dialog" aria-label="Ready-made replies">
      <input v-if="replies.length > 6" ref="search" v-model="typed" type="search" class="input-field" placeholder="Find a reply" aria-label="Find a reply">
      <ul v-if="found.length" class="rp-list">
        <li v-for="r in found" :key="r.id">
          <button type="button" class="rp-item" @click="pick(r)">
            <span class="rp-title">{{ r.title }}</span>
            <span class="rp-body">{{ fillText(r.body, name, person) }}</span>
          </button>
        </li>
      </ul>
      <p v-else class="rp-none">No replies match.</p>
    </div>
  </div>
</template>

<script setup>
// The tenant's ready-made replies, to put in the message being written.
import { computed, nextTick, ref } from 'vue'
import { MessageSquareText } from 'lucide-vue-next'
import { fillText, matchReplies } from '@/utils/textReplies'

const props = defineProps({
  replies: { type: Array, required: true },
  name: { type: String, default: '' },
  person: { type: String, default: '' },
  disabled: Boolean,
})
const emit = defineEmits(['pick'])

const root = ref(null)
const opener = ref(null)
const search = ref(null)
const open = ref(false)
const typed = ref('')
const found = computed(() => matchReplies(props.replies, typed.value))

async function toggle() {
  open.value = !open.value
  typed.value = ''
  if (!open.value) return
  await nextTick()
  ;(search.value || root.value?.querySelector('.rp-item'))?.focus()
}
function close() {
  if (!open.value) return
  open.value = false
  opener.value?.focus()
}
function leave(e) {
  if (!root.value?.contains(e.relatedTarget)) open.value = false
}
function pick(r) {
  open.value = false
  emit('pick', fillText(r.body, props.name, props.person))
}
</script>

<style scoped>
.rp { position: relative; display: flex; }
.rp-pop {
  position: absolute; bottom: calc(100% + 8px); left: 0; z-index: 20; width: min(360px, calc(100vw - 48px)); padding: 8px;
  display: flex; flex-direction: column; gap: 8px; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); box-shadow: 0 8px 24px rgb(0 0 0 / 12%);
}
.rp-list { margin: 0; padding: 0; list-style: none; max-height: 280px; overflow-y: auto; }
.rp-item { display: flex; flex-direction: column; gap: 2px; width: 100%; padding: 8px; border: 0; border-radius: var(--radius-sm); background: none; color: inherit; font: inherit; text-align: left; cursor: pointer; }
.rp-item:hover, .rp-item:focus-visible { background: var(--bg-app); }
.rp-title { font-size: var(--text-sm); font-weight: 600; color: var(--text-primary); }
.rp-body { display: -webkit-box; overflow: hidden; font-size: 12px; line-height: 1.4; color: var(--text-muted); -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.rp-none { margin: 0; padding: 8px; font-size: 13px; color: var(--text-muted); }
</style>
