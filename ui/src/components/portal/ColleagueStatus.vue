<template>
  <!-- How a colleague is now, with their note: "Away · Lunch". Nothing when
       there's nothing to tell. -->
  <span v-if="text" class="colleague-status" :class="tone"><span class="dot" aria-hidden="true"></span><span class="text">{{ text }}</span></span>
</template>

<script setup>
import { computed } from 'vue'
import { presenceOf } from '@/composables/extensionStatus'
import { colleagues } from '@/services/myStatus'

const props = defineProps({ ext: { type: String, required: true } })
const status = computed(() => colleagues.byExt[props.ext])
const text = computed(() => [presenceOf(status.value)?.label, status.value?.note].filter(Boolean).join(' · '))
const tone = computed(() => ({ available: 'free', idle: 'free', away: 'away', dnd: 'dnd', engaged: 'busy', busy: 'busy', ringing: 'busy', onhold: 'busy' })[status.value?.presence] || '')
</script>

<style scoped>
.colleague-status { display: inline-flex; align-items: baseline; gap: 6px; min-width: 0; max-width: 100%; font-size: 12px; color: var(--text-muted); }
.text { min-width: 0; overflow-wrap: anywhere; text-align: left; }
.dot { width: 8px; height: 8px; border-radius: 50%; flex-shrink: 0; background: #94a3b8; }
.free .dot { background: #22c55e; }
.away .dot { background: #f59e0b; }
.busy .dot { background: #f97316; }
.dnd .dot { background: #ef4444; }
</style>
