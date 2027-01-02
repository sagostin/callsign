<!-- What's being said on the softphone's call, as it's said. -->
<script setup>
import { computed, inject, nextTick, ref, watch } from 'vue'
import { captions, turnCaptions } from '@/services/captions'

const toast = inject('toast')
const on = computed(() => ['starting', 'streaming'].includes(captions.state))
const status = computed(() => {
  if (captions.state === 'failed') return captions.error ? `Not available: ${captions.error}.` : 'Stopped'
  if (captions.state === 'starting') return 'Starting…'
  return captions.state === 'streaming' ? 'Live' : 'Off for this call'
})
const empty = computed(() => (captions.state === 'streaming' ? 'Waiting for someone to speak…' : ''))

const turn = async (want) => {
  try {
    await turnCaptions(want)
  } catch (err) {
    toast?.error(err.response?.data?.error || err.message, want ? "Captions didn't start" : "Captions didn't stop")
  }
}

// Keep to the newest line, unless someone scrolled up to read.
const box = ref(null)
watch(() => captions.lines, async () => {
  const el = box.value
  const atEnd = !el || el.scrollHeight - el.scrollTop - el.clientHeight < 40
  await nextTick()
  if (atEnd && box.value) box.value.scrollTop = box.value.scrollHeight
})
</script>

<template>
  <section class="captions" aria-labelledby="call-captions">
    <header>
      <h2 id="call-captions">Captions</h2>
      <span class="state" role="status">{{ status }}</span>
      <button v-if="captions.mode === 'on_demand'" type="button" :disabled="captions.busy" @click="turn(!on)">{{ on ? 'Stop' : 'Start' }}</button>
    </header>
    <ol v-if="captions.lines.length" ref="box" role="log" aria-label="Captions" tabindex="0">
      <!-- The provider's text, never as HTML -->
      <li v-for="(line, i) in captions.lines" :key="line.id || i" :class="{ partial: !line.final }">
        <strong>{{ line.mine ? 'You' : line.speaker || 'Them' }}</strong> {{ line.text }}
      </li>
    </ol>
    <p v-else-if="empty">{{ empty }}</p>
  </section>
</template>

<style scoped>
.captions { padding: 16px 20px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
header { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; }
h2 { margin: 0; font-size: 15px; font-weight: 600; }
.state { flex: 1; font-size: 12px; color: var(--text-muted); }
button { min-height: 32px; padding: 0 12px; background: white; border: 1px solid var(--border-color); border-radius: 8px; font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; }
button:disabled { opacity: 0.5; cursor: default; }
ol { max-height: 260px; margin: 12px 0 0; padding: 0; overflow-y: auto; list-style: none; }
li { padding: 3px 0; font-size: 14px; line-height: 1.45; overflow-wrap: anywhere; }
li.partial { color: var(--text-muted); }
/* Above the call's controls, which stay in view */
@media (max-width: 768px) {
  .captions { order: -1; padding: 12px 16px; }
  ol { max-height: 92px; margin-top: 6px; }
}
p { margin: 12px 0 0; font-size: 13px; color: var(--text-muted); }
</style>
