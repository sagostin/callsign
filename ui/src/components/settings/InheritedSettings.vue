<template>
  <div class="inherited-settings">
    <section v-for="group in groups" :key="group.id" class="is-group">
      <h4 v-if="!hideGroups" class="is-group-title">{{ group.title }}</h4>
      <p v-if="scope === 'tenant' && group.first && !isModuleEnabled(group.items[0].module)" class="is-off">
        {{ MODULE_TITLES[group.items[0].module] || 'This module' }} is turned off for this tenant, so its settings do nothing.
        <router-link :to="{ query: { section: 'modules' } }">Turn it on under Modules</router-link>
      </p>
      <div v-for="s in group.items" :key="s.module + '.' + s.key" class="is-row" :class="{ locked: !!s.locked_by }">
        <div class="is-info">
          <label :for="inputId(s)" class="is-label">{{ s.label }}</label>
          <p class="is-help">{{ s.help }}</p>
          <p class="is-source" :class="sourceClass(s)">{{ sourceText(s) }}</p>
          <p v-if="s.problem" class="is-problem" role="alert">{{ s.problem }}</p>
        </div>

        <div class="is-control">
          <template v-if="s.type === 'bool'">
            <select
              :id="inputId(s)"
              class="input-field is-input"
              :value="s.own === null || s.own === undefined ? 'inherit' : (s.own ? 'on' : 'off')"
              :disabled="!!s.locked_by || busy"
              @change="onBool(s, $event.target.value)"
            >
              <option value="inherit">{{ inheritLabel }} ({{ fmt(s, s.inherited) }})</option>
              <option value="on">On</option>
              <option value="off">Off</option>
            </select>
          </template>
          <template v-else-if="['choice', 'music', 'language', 'voice'].includes(s.type)">
            <select
              :id="inputId(s)"
              class="input-field is-input"
              :value="s.own === null || s.own === undefined ? '' : s.own"
              :disabled="!!s.locked_by || busy"
              @change="onChoice(s, $event.target.value)"
            >
              <option value="">{{ inheritLabel }} ({{ fmt(s, s.inherited) }})</option>
              <option v-for="o in s.options" :key="o.value" :value="o.value">{{ o.label }}</option>
            </select>
            <ListenButton v-if="s.type === 'voice'" :voice="s.own || s.inherited" :system="scope !== 'tenant'" />
          </template>
          <template v-else-if="s.type === 'phone_number'">
            <select
              :id="inputId(s)"
              class="input-field is-input"
              :value="phoneMode(s)"
              :disabled="!!s.locked_by || busy"
              @change="onPhoneMode(s, $event.target.value)"
            >
              <option value="inherit">{{ inheritLabel }} ({{ fmt(s, s.inherited) }})</option>
              <option value="off">Don’t forward</option>
              <option value="number">Forward to…</option>
            </select>
            <input
              v-if="phoneMode(s) === 'number'"
              type="tel"
              class="input-field is-input"
              :value="(s.own || '').trimStart()"
              :aria-label="`${s.label}: number`"
              :placeholder="`Extension or ${locale.example}`"
              :disabled="!!s.locked_by || busy"
              @input="onPhone(s, $event.target)"
            >
          </template>
          <template v-else>
            <div class="is-number">
              <input
                :id="inputId(s)"
                type="number"
                class="input-field is-input"
                :min="s.min"
                :max="s.max"
                step="1"
                :value="s.own ?? ''"
                :placeholder="`${inheritLabel}: ${s.inherited}`"
                :disabled="!!s.locked_by || busy"
                @input="onNumber(s, $event.target)"
              >
              <span class="is-unit">{{ s.unit }}</span>
            </div>
            <span class="is-range" v-if="s.min !== undefined && s.max !== undefined">{{ s.min }}–{{ s.max }}</span>
          </template>

          <div class="is-actions">
            <label v-if="canLock && s.own !== null && s.own !== undefined" class="is-lock" :title="lockTitle">
              <input type="checkbox" :checked="s.own_locked" :disabled="busy" @change="emitSet(s, s.own, $event.target.checked)">
              Lock
            </label>
            <button
              v-if="s.own !== null && s.own !== undefined && !s.locked_by"
              type="button"
              class="is-reset"
              :disabled="busy"
              @click="emitSet(s, null, false)"
            >
              {{ resetLabel }}
            </button>
          </div>
        </div>
      </div>
    </section>
    <p v-if="!settings.length" class="is-empty">No settings to show.</p>
  </div>
</template>

<script setup>
// One list for every scope's settings (system, plan, tenant, extension).
// Each row shows the value this scope gets, where it comes from, and lets
// the scope set its own value, clear it, or (system and plan) lock it.
// The parent keeps each change (@set) until its Save: useInheritedSettings.
import { computed } from 'vue'
import { useLocale } from '@/services/locale'
import { useModules } from '@/services/modules'
import ListenButton from '@/components/audio/ListenButton.vue'

const locale = useLocale()
const { isModuleEnabled } = useModules()

const props = defineProps({
  settings: { type: Array, default: () => [] },
  scope: { type: String, required: true }, // system | profile | tenant | site | extension_profile | extension
  busy: { type: Boolean, default: false }, // being saved
  hideGroups: { type: Boolean, default: false }, // when the page already titles them
})
const emit = defineEmits(['set'])

const MODULE_TITLES = { voicemail: 'Voicemail', call_handling: 'Call handling', recording: 'Call recording', transcription: 'Transcription', fax: 'Fax', scheduled_calls: 'Wake-up & scheduled calls', sign_in: 'Sign-in' }
const SCOPE_NAMES = { system: 'the system', profile: 'the plan', tenant: 'the tenant', extension: 'this extension' }

const canLock = computed(() => props.scope === 'system' || props.scope === 'profile')
const inheritLabel = computed(() => ({ system: 'Default', extension_profile: 'Not set' }[props.scope] || 'Inherit'))
const resetLabel = computed(() => ({ system: 'Use default', extension_profile: 'Don’t set' }[props.scope] || 'Inherit'))
const lockTitle = computed(() =>
  props.scope === 'system'
    ? 'Plans, tenants and extensions can’t change a locked value'
    : 'Tenants and extensions on this plan can’t change a locked value')

const groups = computed(() => {
  const out = []
  for (const s of props.settings) {
    const id = `${s.module}/${s.group}`
    let g = out.find(x => x.id === id)
    if (!g) {
      g = { id, title: `${MODULE_TITLES[s.module] || s.module} · ${s.group}`, items: [], first: !out.some((o) => o.items[0].module === s.module) }
      out.push(g)
    }
    g.items.push(s)
  }
  return out
})

const keyOf = (s) => `${s.module}.${s.key}`
const inputId = (s) => `setting-${props.scope}-${s.module}-${s.key}`

function fmt(s, v) {
  if (s.type === 'bool') return v ? 'on' : 'off'
  // Music folders, languages and voices keep the name they were given.
  if (['music', 'language', 'voice'].includes(s.type)) return (s.options || []).find(o => o.value === v)?.label ?? String(v)
  if (s.type === 'choice') return (s.options || []).find(o => o.value === v)?.label?.toLowerCase() ?? String(v)
  if (s.type === 'phone_number') return v ? `forward to ${v}` : 'don’t forward'
  return s.unit ? `${v} ${s.unit}` : String(v)
}

function from(source, name) {
  if (source === 'default') return 'the built-in default'
  if (source === 'profile') return name ? `the plan “${name}”` : 'the plan'
  if (source === 'extension_profile') return name ? `the extension profile “${name}”` : 'its extension profile'
  if (source === 'site') return name ? `the site “${name}”` : 'its site'
  return SCOPE_NAMES[source] || source
}

function sourceText(s) {
  if (s.locked_by) {
    return `Locked by ${from(s.locked_by, s.source_name)}: ${fmt(s, s.value)}.`
  }
  if (props.scope === 'extension_profile') {
    return s.own !== null && s.own !== undefined ? `${s.changed ? 'Set here once saved' : 'Set here'}, unless the extension has its own.` : `Left to the extension. Without its own: ${fmt(s, s.inherited)}, from ${from(s.inherited_source)}.`
  }
  if (props.scope === 'site' && s.own) return `${s.changed ? 'Set here once saved' : 'Set here'}, unless the extension or its profile has its own.`
  if (s.own !== null && s.own !== undefined) {
    const lock = s.own_locked ? ' Locked for lower levels.' : ''
    return `${s.changed ? 'Set here once saved' : 'Set here'}. Without it: ${fmt(s, s.inherited)}, from ${from(s.inherited_source)}.${lock}`
  }
  const v = fmt(s, s.value)
  return `${v.charAt(0).toUpperCase()}${v.slice(1)}, from ${from(s.source, s.source_name)}.`
}

function sourceClass(s) {
  if (s.locked_by) return 'is-src-locked'
  if (s.own !== null && s.own !== undefined) return 'is-src-own'
  return ''
}

function emitSet(s, value, locked) {
  emit('set', s, value, !!locked)
}

function onBool(s, v) {
  emitSet(s, v === 'inherit' ? null : v === 'on', v === 'inherit' ? false : s.own_locked)
}

function onChoice(s, v) {
  emitSet(s, v === '' ? null : v, v === '' ? false : s.own_locked)
}

// A number has three states: inherit, off ('') and a number. Picking
// "Forward to" opens the box; until something is typed it holds a space.
const phoneMode = (s) => (s.own ? 'number' : s.own === '' ? 'off' : 'inherit')

function onPhoneMode(s, mode) {
  emitSet(s, { number: ' ', off: '' }[mode] ?? null, mode !== 'inherit' && s.own_locked)
}

const onPhone = (s, el) => emitSet(s, el.value.trim() ? el.value : ' ', s.own_locked)
const onNumber = (s, el) => emitSet(s, el.value === '' ? null : Number(el.value), el.value !== '' && s.own_locked)
</script>

<style scoped>
/* The panel sits in pages and modals of different widths, so it stacks by
   its own width, not the window's. */
.inherited-settings { display: flex; flex-direction: column; gap: 20px; container-type: inline-size; }
.is-group-title { font-size: 12px; font-weight: 500; color: var(--text-muted); margin: 0 0 8px; }
.is-off { margin: 0 0 8px; padding: 8px 12px; border-radius: var(--radius-sm, 6px); background: var(--status-warn-bg); color: var(--status-warn); font-size: 13px; }
.is-off a { color: inherit; font-weight: 600; text-decoration: underline; }
.is-row { display: grid; grid-template-columns: minmax(0, 1fr) 240px; gap: 8px 24px; align-items: start; padding: 14px 16px; background: var(--bg-app, #f8fafc); border-radius: var(--radius-sm, 6px); margin-bottom: 8px; }
.is-row.locked { opacity: .85; }
.is-info { min-width: 0; }
.is-label { display: block; font-size: 14px; font-weight: 600; margin-bottom: 2px; }
.is-help { font-size: 12px; color: var(--text-muted); margin: 0; }
.is-source { font-size: 12px; margin: 6px 0 0; color: var(--text-secondary, #475569); }
.is-problem { font-size: 12px; margin: 4px 0 0; color: var(--status-bad, #b91c1c); }
.is-src-own { color: var(--primary-color, #4f46e5); }
.is-src-locked { color: #b45309; }
.is-control { display: flex; flex-direction: column; align-items: stretch; gap: 4px; }
.is-number { display: flex; align-items: center; gap: 6px; }
.is-input { width: 100%; min-width: 0; }
.is-number .is-input { flex: 1; }
.is-unit, .is-range { font-size: 12px; color: var(--text-muted); }
.is-unit { width: 52px; flex: 0 0 52px; }
.is-range { text-align: right; }
.is-actions { display: flex; justify-content: flex-end; align-items: center; gap: 12px; }
.is-actions:empty { display: none; }
.is-lock { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-secondary, #475569); cursor: pointer; }
.is-reset { background: none; border: none; color: var(--primary-color, #4f46e5); font-size: 12px; font-weight: 500; cursor: pointer; padding: 0; }
.is-reset:disabled { opacity: .5; cursor: default; }
.is-empty { font-size: 13px; color: var(--text-muted); }
@container (max-width: 520px) {
  .is-row { grid-template-columns: 1fr; }
  .is-range, .is-actions { text-align: left; justify-content: flex-start; }
}
</style>
