<template>
  <div class="dest-picker" :class="{ sm: size === 'sm' }">
    <select
      class="dp-control dp-type"
      :value="type || ''"
      :disabled="disabled"
      :aria-label="typeAriaLabel"
      @change="onType($event.target.value)"
    >
      <option v-if="!type" value="" disabled>{{ typePlaceholder }}</option>
      <option v-for="t in typeChoices" :key="t.type" :value="t.type">{{ t.label }}</option>
    </select>

    <select
      v-if="kind === 'entity' || kind === 'mailbox' || kind === 'fax_box'"
      class="dp-control dp-target"
      :value="selectedValue"
      :disabled="disabled"
      :aria-label="targetAriaLabel"
      @change="emit('update:target', $event.target.value)"
    >
      <option value="" disabled>{{ targetPlaceholder }}</option>
      <option v-if="unmatched" :value="String(target)">{{ unmatchedLabel }}</option>
      <option v-for="o in targetOptions" :key="o.value" :value="String(o.value)">
        {{ o.detail ? `${o.label} (${o.detail})` : o.label }}
      </option>
    </select>

    <input
      v-else-if="kind === 'number'"
      class="dp-control dp-target"
      type="tel"
      inputmode="tel"
      :value="target"
      :disabled="disabled"
      :placeholder="placeholder || locale.example"
      :aria-label="targetAriaLabel"
      @input="onNumber"
    />

    <input
      v-else-if="kind === 'text'"
      class="dp-control dp-target"
      type="text"
      :value="target"
      :disabled="disabled"
      :placeholder="currentExtra?.placeholder || placeholder"
      :aria-label="targetAriaLabel"
      @input="emit('update:target', $event.target.value)"
    />
  </div>
</template>

<script setup>
// One "send the call to…" control: a destination type, then the item, number
// or nothing that type needs. The types and items come from the server
// (services/destinations.js), so only what this tenant can use is offered.
//
//   <DestinationPicker v-model:type="form.exit_action" v-model:target="form.exit_destination"
//     :allowed-types="['extension', 'voicemail', 'hangup']"
//     :exclude="{ type: 'queue', value: form.extension }" />
//
// extraTypes adds choices the server list doesn't have (IVR "repeat",
// a raw "custom" dialplan action...): [{ type, label, target: 'none'|'text'|'number', placeholder }].
import { computed } from 'vue'
import { useDestinations } from '@/services/destinations'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const props = defineProps({
  type: { type: String, default: '' },
  target: { type: [String, Number], default: '' },
  // Restrict to these destination types (server order is kept).
  allowedTypes: { type: Array, default: null },
  // Hide the item being edited: { type, value, id }.
  exclude: { type: Object, default: null },
  extraTypes: { type: Array, default: () => [] },
  placeholder: { type: String, default: '' },
  typePlaceholder: { type: String, default: 'Select…' },
  size: { type: String, default: '' }, // 'sm' for table rows
  disabled: { type: Boolean, default: false },
  label: { type: String, default: 'Destination' }, // for screen readers
})

const emit = defineEmits(['update:type', 'update:target'])

const { destinationState: ds, findType, findOption, typeLabel } = useDestinations()

const typeAriaLabel = computed(() => `${props.label} type`)
const targetAriaLabel = computed(() => props.label)

const currentType = computed(() => findType(props.type))
const currentExtra = computed(() => props.extraTypes.find((x) => x.type === props.type) || null)

const typeChoices = computed(() => {
  const allowed = props.allowedTypes
  const list = ds.types
    .filter((t) => !allowed || allowed.includes(t.type))
    .map((t) => ({ type: t.type, label: t.label }))
  for (const x of props.extraTypes) list.push({ type: x.type, label: x.label })
  // Keep a saved type visible even when it isn't offered (module turned off,
  // or not loaded yet), so the form shows what is stored rather than a blank.
  if (props.type && !list.some((t) => t.type === props.type)) {
    const name = typeLabel(props.type)
    list.push({ type: props.type, label: ds.loaded ? `${name} (not available)` : name })
  }
  return list
})

// What the second control is: entity/mailbox (select), number, text, none.
const kind = computed(() => {
  if (!props.type) return 'none'
  if (currentExtra.value) return currentExtra.value.target || 'none'
  if (currentType.value) return currentType.value.target
  // Unknown type (not loaded, load failed, or not offered): keep the stored
  // target editable as text.
  return props.target !== '' && props.target !== null && props.target !== undefined ? 'text' : 'none'
})

const matched = computed(() => findOption(currentType.value, props.target))

const targetOptions = computed(() => {
  const opts = currentType.value?.options || []
  const ex = props.exclude
  if (!ex || ex.type !== props.type) return opts
  return opts.filter((o) => {
    if (matched.value && o === matched.value) return true // never hide what is selected
    if (ex.value !== undefined && ex.value !== '' && String(o.value) === String(ex.value)) return false
    if (ex.id !== undefined && ex.id !== null && ex.id !== '' && String(o.id) === String(ex.id)) return false
    return true
  })
})

const hasTarget = computed(() => props.target !== '' && props.target !== null && props.target !== undefined)
const unmatched = computed(() => hasTarget.value && !matched.value)
const unmatchedLabel = computed(() => (ds.loaded ? `${props.target} (not found)` : String(props.target)))
const selectedValue = computed(() => {
  if (!hasTarget.value) return ''
  return matched.value ? String(matched.value.value) : String(props.target)
})

const targetPlaceholder = computed(() => {
  if (props.placeholder) return props.placeholder
  if (ds.loading && !ds.loaded) return 'Loading…'
  if (!targetOptions.value.length) return `No ${typeLabel(props.type).toLowerCase()} items`
  if (kind.value === 'mailbox') return 'Select mailbox…'
  if (kind.value === 'fax_box') return 'Select fax box…'
  return 'Select…'
})

function onType(value) {
  if (value === props.type) return
  emit('update:type', value)
  emit('update:target', '')
}

// Digits, * and #, with an optional leading +.
function onNumber(e) {
  const raw = e.target.value
  const clean = raw.replace(/[^0-9*#+]/g, '').replace(/(?!^)\+/g, '')
  if (clean !== raw) e.target.value = clean
  emit('update:target', clean)
}
</script>

<style scoped>
.dest-picker {
  display: flex;
  gap: 8px;
  align-items: center;
  min-width: 0;
}

.dp-control {
  padding: 8px 10px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: 14px;
  background: white;
  color: var(--text-primary);
  outline: none;
  min-width: 0;
}
.dp-control:focus { border-color: var(--primary-color); }
.dp-control:disabled { opacity: 0.6; cursor: not-allowed; }

.dp-type { flex: 0 0 auto; width: 11rem; max-width: 45%; }
.dp-target { flex: 1 1 auto; width: 100%; }

.dest-picker.sm { gap: 6px; }
.dest-picker.sm .dp-control { padding: 6px 8px; font-size: 13px; }
.dest-picker.sm .dp-type { width: 9.5rem; }
</style>
