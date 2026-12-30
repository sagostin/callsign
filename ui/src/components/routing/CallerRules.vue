<template>
  <div>
    <p class="hint">Send certain callers somewhere else. The first rule that matches the caller is used. Everyone else goes where this number usually sends calls.</p>
    <ol v-if="rules.length" class="rules">
      <li v-for="(r, i) in rules" :key="r.key">
        <div class="top">
          <input v-model="r.name" class="input-field" :aria-label="`Name of rule ${i + 1}`" placeholder="Name, e.g. Key customers" maxlength="60">
          <span class="row-btns">
            <button type="button" class="icon-btn" :disabled="i === 0" :aria-label="`Move ${r.name || 'rule'} up`" @click="move(i, -1)"><ArrowUp /></button>
            <button type="button" class="icon-btn" :disabled="i === rules.length - 1" :aria-label="`Move ${r.name || 'rule'} down`" @click="move(i, 1)"><ArrowDown /></button>
            <button type="button" class="icon-btn" :aria-label="`Remove ${r.name || 'rule'}`" @click="rules.splice(i, 1)"><Trash2 /></button>
          </span>
        </div>
        <div class="group">
          <label :for="`cr-callers-${r.key}`">Callers</label>
          <textarea :id="`cr-callers-${r.key}`" v-model="r.callers" class="input-field" rows="3" :placeholder="`${locale.example}\n${start}*`" :aria-describedby="`cr-help-${r.key}`"></textarea>
          <span :id="`cr-help-${r.key}`" class="hint">One number per line. End with * for every number that starts that way, such as {{ start }}*.</span>
          <label class="check"><input v-model="r.hidden" type="checkbox"> Callers who hide their number</label>
        </div>
        <div class="group">
          <label>Send them to</label>
          <DestinationPicker v-model:type="r.destinationType" v-model:target="r.destinationTarget" :label="`Destination of ${r.name || `rule ${i + 1}`}`" />
        </div>
        <div class="group">
          <label :for="`cr-tone-${r.key}`">Ring tone name</label>
          <input :id="`cr-tone-${r.key}`" v-model="r.alertInfo" class="input-field" maxlength="40" placeholder="Same as the number's">
        </div>
      </li>
    </ol>
    <button type="button" class="btn-secondary" :disabled="rules.length >= 20" @click="add">Add a caller rule</button>
  </div>
</template>

<script setup>
// The caller rules of a number. The parent holds the list, made by
// rulesFromServer and sent back with rulesToServer (services/callerRules.js).
import { computed } from 'vue'
import { ArrowUp, ArrowDown, Trash2 } from 'lucide-vue-next'
import DestinationPicker from '../common/DestinationPicker.vue'
import { newRule } from '../../services/callerRules'
import { useLocale } from '@/services/locale'

const locale = useLocale()
// The country code and the digits after it: an area in most countries.
const start = computed(() => locale.example.slice(0, locale.calling_code.length + 4))

const rules = defineModel({ type: Array, required: true })

const add = () => rules.value.push(newRule())
const move = (i, by) => {
  const [r] = rules.value.splice(i, 1)
  rules.value.splice(i + by, 0, r)
}
</script>

<style scoped>
.hint { display: block; margin: 0; font-size: 12px; line-height: 1.45; color: var(--text-muted); max-width: 65ch; }
.rules { list-style: none; margin: 16px 0; padding: 0; }
.rules li { padding: 16px 0; border-bottom: 1px solid var(--border-color); }
.rules li:first-child { padding-top: 0; }
.top { display: flex; gap: 8px; align-items: center; margin-bottom: 12px; }
.row-btns { display: flex; }
.icon-btn { display: flex; padding: 6px; border: none; border-radius: 6px; background: none; color: var(--text-muted); cursor: pointer; }
.icon-btn:hover:not(:disabled) { background: var(--bg-app); color: var(--text-primary); }
.icon-btn:disabled { opacity: 0.3; cursor: not-allowed; }
.icon-btn svg { width: 16px; height: 16px; }
.group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
.group > label:not(.check) { font-size: 12px; font-weight: 600; color: var(--text-primary); }
.check { display: flex; align-items: center; gap: 8px; font-size: var(--text-sm); font-weight: 500; cursor: pointer; }
.input-field { width: 100%; min-width: 0; box-sizing: border-box; padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: var(--text-sm); color: var(--text-primary); background: white; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
textarea.input-field { resize: vertical; }
.btn-secondary { margin-top: 12px; padding: 8px 16px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: white; font-size: var(--text-sm); font-weight: 500; cursor: pointer; }
.btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
</style>
