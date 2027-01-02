<template>
  <div class="nr">
    <div v-if="rows.length" class="nr-row nr-head" :class="{ turn: inTurn }">
      <span>Number</span><span v-if="!inTurn">Start after</span><span>Ring for</span>
      <span title="Whoever answers presses 1 to take the call, so a mobile's own voicemail can't take it">Press 1</span><span></span>
    </div>
    <div v-for="(t, i) in rows" :key="i" class="nr-row" :class="{ turn: inTurn }">
      <input v-model="t.number" class="input-field ch-input" :placeholder="`Extension or ${locale.example}`" :aria-label="`Number ${i + 1}`" @change="t.confirm = isOutside(t.number)">
      <label v-if="!inTurn" class="nr-num"><input v-model.number="t.delay" type="number" min="0" max="300" class="input-field ch-input" :aria-label="`Start number ${i + 1} after`"> s</label>
      <label class="nr-num"><input v-model.number="t.timeout" type="number" min="5" max="300" class="input-field ch-input" :aria-label="`Ring number ${i + 1} for`"> s</label>
      <input v-model="t.confirm" type="checkbox" :aria-label="`Whoever answers number ${i + 1} presses 1`">
      <button type="button" class="ch-icon" :aria-label="`Remove number ${i + 1}`" @click="rows.splice(i, 1)"><X /></button>
    </div>
    <button v-if="rows.length < 10" type="button" class="ch-link" @click="add">+ Add a number</button>
  </div>
</template>

<script setup>
// Numbers to ring, each with its delay, ring time and "press 1".
import { X } from 'lucide-vue-next'
import { isOutside } from '@/services/callHandling'
import './calls.css'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const rows = defineModel({ type: Array, required: true })
defineProps({ inTurn: { type: Boolean, default: false } })
const add = () => rows.value.push({ number: '', delay: rows.value.at(-1)?.delay || 0, timeout: 30, confirm: false })
</script>

<style scoped>
.nr-row { display: grid; grid-template-columns: minmax(0, 1fr) 84px 84px 52px 28px; gap: 8px; align-items: center; margin-bottom: 6px; }
.nr-row.turn { grid-template-columns: minmax(0, 1fr) 84px 52px 28px; }
.nr-head { font-size: 12px; color: var(--text-muted); }
.nr-num { display: flex; align-items: center; gap: 4px; font-size: 13px; color: var(--text-muted); }
.nr-row > input[type=checkbox] { justify-self: center; }
@media (max-width: 640px) {
  .nr-row, .nr-row.turn { grid-template-columns: 1fr 1fr 40px 28px; }
  .nr-row.turn { grid-template-columns: 1fr 40px 28px; }
  .nr-row > :first-child { grid-column: 1 / -1; }
}
</style>
