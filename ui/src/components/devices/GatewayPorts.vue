<template>
  <div class="gp">
    <div class="fill">
      <FormField label="Put extensions" for="gp-first">
        <input id="gp-first" v-model="fill.first" class="input-field" inputmode="numeric" placeholder="101">
      </FormField>
      <FormField label="to" for="gp-last">
        <input id="gp-last" v-model="fill.last" class="input-field" inputmode="numeric" placeholder="148">
      </FormField>
      <FormField label="from port" for="gp-start">
        <input id="gp-start" v-model.number="fill.start" type="number" min="1" :max="ports" class="input-field">
      </FormField>
      <button type="button" class="btn btn-secondary" :disabled="!fillable" @click="doFill">Fill ports</button>
    </div>
    <p v-if="filled" class="note" role="status">{{ filled }}</p>

    <datalist id="gp-extensions">
      <option v-for="e in extensions" :key="e.id" :value="e.extension">{{ e.name }}</option>
    </datalist>

    <div class="table-wrap">
      <table>
        <thead><tr><th>Port</th><th>Extension</th><th>Label</th><th>Status</th><th><span class="sr-only">Settings</span></th></tr></thead>
        <tbody>
          <template v-for="n in ports" :key="n">
            <tr :data-field="`port-${n}`">
              <td class="num">{{ n }}</td>
              <td>
                <input :value="typed[n] ?? numberOf(at[n])" list="gp-extensions" class="input-field" :class="{ bad: errors[`port-${n}`] }"
                  :aria-label="`Extension on port ${n}`" placeholder="Empty" autocomplete="off" @input="setExtension(n, $event.target.value)">
                <span v-if="errors[`port-${n}`]" class="problem" role="alert">{{ errors[`port-${n}`] }}</span>
                <span v-else-if="at[n] && nameOf(at[n])" class="who">{{ nameOf(at[n]) }}</span>
              </td>
              <td><input v-if="at[n]" v-model="at[n].label" class="input-field" :aria-label="`Label of port ${n}`" placeholder="The extension's name"></td>
              <td class="state"><template v-if="at[n]">{{ status(at[n]) }}</template></td>
              <td>
                <button v-if="at[n]" type="button" class="btn-link" :aria-expanded="open === n" @click="open = open === n ? 0 : n">
                  {{ at[n].config_additions ? 'Settings (own)' : 'Settings' }}
                </button>
              </td>
            </tr>
            <tr v-if="open === n && at[n]" class="more">
              <td colspan="5">
                <AdditionsField :id="`gp-${n}-add`" v-model="at[n].config_additions" each :label="`Extra settings for port ${n}`" hint="For this port alone. They win over all the others." />
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import AdditionsField from './AdditionsField.vue'
import { fillPorts } from '@/services/gatewayPorts'

const props = defineProps({
  lines: { type: Array, required: true },
  ports: { type: Number, required: true },
  extensions: { type: Array, required: true },
  errors: { type: Object, default: () => ({}) },
  // Extensions whose ports are signed in, null when it isn't known.
  signedIn: { type: Array, default: null },
})
const emit = defineEmits(['update:lines', 'typed'])

const at = computed(() => Object.fromEntries(props.lines.filter((l) => l.extension_id).map((l) => [l.line_number, l])))
const byId = computed(() => new Map(props.extensions.map((e) => [e.id, e])))
const byNumber = computed(() => new Map(props.extensions.map((e) => [e.extension, e])))
const numberOf = (l) => (l ? byId.value.get(l.extension_id)?.extension || l.extension?.extension || '' : '')
const nameOf = (l) => byId.value.get(l.extension_id)?.name || ''
const status = (l) => {
  if (!props.signedIn || !l.id) return ''
  return props.signedIn.includes(numberOf(l)) ? 'Signed in' : 'Offline'
}

// What was typed on a port and isn't an extension (yet).
const typed = ref({})
const setExtension = (n, text) => {
  const number = text.trim()
  const ext = byNumber.value.get(number)
  const rest = props.lines.filter((l) => l.extension_id && l.line_number !== n)
  const { [n]: _, ...others } = typed.value
  typed.value = number && !ext ? { ...others, [n]: text } : others
  // Who was here leaves with their settings: those are of their port.
  if (ext) rest.push({ line_number: n, line_type: 'line', extension_id: ext.id, label: '', config_additions: '' })
  emit('update:lines', rest)
  emit('typed', typed.value)
}

const open = ref(0)
const fill = ref({ first: '', last: '', start: 1 })
const filled = ref('')
const fillable = computed(() => /^\d+$/.test(fill.value.first) && /^\d+$/.test(fill.value.last) && fill.value.start >= 1)
const doFill = () => {
  const r = fillPorts(props.lines, props.ports, props.extensions, fill.value)
  emit('update:lines', r.lines)
  const some = (n) => `${n} extension${n === 1 ? '' : 's'}`
  filled.value = !r.added && !r.left.length ? "No extensions in that range, or they're on a port already."
    : `Put ${some(r.added)} on a port.${r.left.length ? ` No port left for ${r.left.length > 5 ? some(r.left.length) : r.left.join(', ')}.` : ''}`
}
</script>

<style scoped>
.gp { grid-column: 1 / -1; min-width: 0; }
.fill { display: flex; flex-wrap: wrap; gap: 12px; align-items: flex-end; margin-bottom: 12px; }
.fill .ff { width: 110px; }
.note { margin: 0 0 12px; font-size: var(--text-sm); color: var(--text-secondary); }
.table-wrap { border: 1px solid var(--border-color); border-radius: var(--radius-sm); max-height: 560px; overflow: auto; }
table { width: 100%; border-collapse: collapse; font-size: var(--text-sm); }
th { position: sticky; top: 0; z-index: 1; background: var(--bg-card); text-align: left; font-size: var(--text-xs); color: var(--text-secondary); font-weight: 600; }
th, td { padding: 6px 10px; border-bottom: 1px solid var(--border-color); vertical-align: top; }
td .input-field { min-width: 96px; padding: 6px 8px; }
td .input-field.bad { border-color: var(--status-bad); }
.num, .state, td:last-child { padding-top: 13px; white-space: nowrap; }
.state { color: var(--text-secondary); min-width: 72px; }
.who, .problem { display: block; margin-top: 3px; font-size: var(--text-xs); color: var(--text-secondary); }
.problem { color: var(--status-bad); }
.more td { background: var(--bg-hover); padding: 12px; white-space: normal; }
.btn-link { background: none; border: none; padding: 0; color: var(--primary-color); cursor: pointer; font-size: var(--text-sm); }
</style>
