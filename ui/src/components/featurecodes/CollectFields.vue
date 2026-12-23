<template>
  <div class="collect">
    <p v-if="!rows.length" class="collect-empty">Nothing is asked for: the request goes as soon as the code is dialled.</p>
    <div v-for="(r, i) in rows" :key="i" class="collect-row">
      <div class="collect-grid">
        <label class="collect-field">
          <span>Name</span>
          <input v-model.trim="r.name" class="input-field mono" placeholder="item" spellcheck="false" @input="emitRows" />
        </label>
        <label class="collect-field wide">
          <span>Prompt</span>
          <input v-model="r.prompt" class="input-field" placeholder="Enter the item code, then press pound." @input="emitRows" />
        </label>
        <label class="collect-field narrow">
          <span>Fewest</span>
          <input v-model.number="r.min" type="number" min="1" max="20" class="input-field" @input="emitRows" />
        </label>
        <label class="collect-field narrow">
          <span>Most</span>
          <input v-model.number="r.max" type="number" min="1" max="20" class="input-field" @input="emitRows" />
        </label>
        <label class="collect-field narrow">
          <span>Ends with</span>
          <select v-model="r.terminator" class="input-field" @change="emitRows">
            <option value="#">#</option>
            <option value="">The most digits</option>
          </select>
        </label>
      </div>
      <button type="button" class="btn-link collect-remove" :aria-label="`Remove ${r.name || 'this entry'}`" @click="remove(i)">Remove</button>
    </div>
    <button v-if="rows.length < 3" type="button" class="btn-secondary btn-sm" @click="add">Ask for digits</button>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'

// v-model is the collect param: a JSON list of
// { name, prompt, min, max, terminator }, or "" for none.
const props = defineProps({ modelValue: { type: String, default: '' } })
const emit = defineEmits(['update:modelValue'])

const parse = (v) => {
  try { const r = JSON.parse(v || '[]'); return Array.isArray(r) ? r : [] } catch { return [] }
}
const rows = ref(parse(props.modelValue))
let last = props.modelValue
watch(() => props.modelValue, (v) => { if (v !== last) rows.value = parse(v) })

const emitRows = () => {
  last = rows.value.length ? JSON.stringify(rows.value) : ''
  emit('update:modelValue', last)
}
const add = () => {
  rows.value.push({ name: rows.value.length ? 'quantity' : 'item', prompt: '', min: 1, max: 4, terminator: '#' })
  emitRows()
}
const remove = (i) => {
  rows.value.splice(i, 1)
  emitRows()
}
</script>

<style scoped>
.collect { display: flex; flex-direction: column; gap: 10px; }
.collect-empty { margin: 0; font-size: 13px; color: var(--text-muted); }
.collect-row { display: flex; flex-direction: column; gap: 6px; padding: 10px; border: 1px solid var(--border-color); border-radius: 6px; }
.collect-grid { display: grid; grid-template-columns: 1fr 2.4fr 0.7fr 0.7fr 1.1fr; gap: 8px; }
.collect-field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-secondary); }
.collect-remove { align-self: flex-end; font-size: 12px; }
.collect > .btn-sm { align-self: flex-start; }
@media (max-width: 720px) { .collect-grid { grid-template-columns: 1fr 1fr; } .collect-field.wide { grid-column: 1 / -1; } }
</style>
