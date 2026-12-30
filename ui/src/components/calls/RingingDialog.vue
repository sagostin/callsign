<template>
  <CallDialog title="A call comes in: ringing" :error="error" :saving="saving" @close="emit('close')" @save="save">
    <p class="ch-hint">For calls that none of the rules above it take.</p>
    <label class="time">Ring the phones and apps for
      <input v-model="time" type="number" min="5" max="300" class="ch-input" :placeholder="String(inherited ?? '')"> seconds
      <span class="ch-hint">Leave empty for the usual time{{ inherited ? ` (${inherited} s)` : '' }}.</span>
    </label>
    <section>
      <label class="ch-check"><input v-model="on" type="checkbox"> <strong>Ring other numbers as well</strong> (follow me)</label>
      <p class="ch-hint">Same delay: they ring together. Rising delays: one after another. <strong>*21</strong> turns this on and off. Outside numbers need this extension's permission to call them.</p>
      <NumberRows v-if="on" v-model="rows" />
    </section>
  </CallDialog>
</template>

<script setup>
// The extension's ring time and follow me.
import { computed, ref, watch } from 'vue'
import CallDialog from './CallDialog.vue'
import NumberRows from './NumberRows.vue'
import { numberRows, numbersToSend } from '@/services/callHandling'

const props = defineProps({
  ext: { type: Object, required: true },
  settings: { type: Array, required: true },
  saver: { type: Function, required: true },
})
const emit = defineEmits(['close'])
const e = props.ext
const inherited = computed(() => props.settings.find((s) => s.key === 'ring_timeout')?.inherited)
const time = ref(e.call_timeout || '')
const on = ref(!!e.follow_me_enabled)
const saved = e.follow_me_destinations?.length ? e.follow_me_destinations : e.follow_me_destination ? [{ number: e.follow_me_destination }] : []
const rows = ref(numberRows(saved))
watch(on, (v) => { if (v && !rows.value.length) rows.value.push({ number: '', delay: 0, timeout: 30, confirm: false }) }, { immediate: true })
const error = ref('')
const saving = ref(false)

async function save() {
  error.value = ''
  const list = numbersToSend(rows.value)
  if (on.value && !list.length) { error.value = 'Add a number to ring'; return }
  saving.value = true
  try {
    await props.saver({ call_timeout: Number(time.value) || null, follow_me_enabled: on.value, follow_me_destinations: list })
    emit('close')
  } catch (err) {
    error.value = err.data?.error || err.message || "Couldn't save"
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.time { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; font-size: 14px; }
.time .ch-input { width: 90px; }
section { display: flex; flex-direction: column; gap: 10px; }
</style>
