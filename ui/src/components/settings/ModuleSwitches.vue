<!-- A tenant's capability modules, each saved as it is changed. -->
<template>
  <div v-for="mod in shown" :key="mod.key" class="module-card">
    <div class="module-row">
      <div>
        <h4>
          {{ mod.label }}
          <span class="module-state" :class="mod.enabled ? 'on' : 'off'">{{ mod.enabled ? 'On' : 'Off' }}</span>
        </h4>
        <p>{{ mod.description }}</p>
        <p class="module-source">{{ sourceText(mod) }}</p>
      </div>
      <select
        class="module-select"
        :value="mod.override === null || mod.override === undefined ? 'inherit' : (mod.override ? 'on' : 'off')"
        :disabled="saving === mod.key"
        :aria-label="`${mod.label} setting`"
        @change="change(mod, $event.target.value)"
      >
        <option value="inherit">Plan default ({{ inherited(mod) ? 'on' : 'off' }})</option>
        <option value="on" :disabled="!mod.allowed_by_plan">On{{ mod.allowed_by_plan ? '' : ' (not in plan)' }}</option>
        <option value="off">Off</option>
      </select>
    </div>
    <div v-if="!mod.enabled && mod.effects?.length" class="module-effects">
      <span class="effects-title">While it's off:</span>
      <ul>
        <li v-for="e in mod.effects" :key="e">{{ e }}</li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { computed, inject, ref } from 'vue'

const props = defineProps({
  modules: { type: Array, required: true },
  save: { type: Function, required: true }, // (key, true | false | null) => response with the new list
})
const emit = defineEmits(['update', 'failed'])
const toast = inject('toast')

const saving = ref(null)
const redraw = ref(0)
// A new array redraws the selects, which puts back a choice not made after all.
const shown = computed(() => (redraw.value, props.modules.map((m) => ({ ...m }))))

// What the module would be without the tenant's own setting.
const inherited = (mod) => mod.plan_value ?? mod.default

function sourceText(mod) {
  if (!mod.allowed_by_plan) return "Not included in this tenant's plan. A system admin can change the plan."
  if (mod.source === 'tenant') return `Set for this tenant (the plan default is ${inherited(mod) ? 'on' : 'off'}).`
  if (mod.source === 'profile') return "Following the tenant's plan."
  return 'Following the system default.'
}

async function change(mod, value) {
  const enabled = value === 'inherit' ? null : value === 'on'
  const turningOff = enabled === false || (enabled === null && !inherited(mod))
  if (mod.enabled && turningOff && !(await askFirst(`Turn off ${mod.label} for this tenant?\n\n${(mod.effects || []).map((e) => '• ' + e).join('\n')}\n\nExisting data (mailboxes, messages) is kept.`, 'Turn off'))) {
    redraw.value++
    return
  }
  saving.value = mod.key
  try {
    const res = await props.save(mod.key, enabled)
    const list = Array.isArray(res.data) ? res.data : []
    emit('update', list)
    toast?.success(`${mod.label} is now ${list.find((m) => m.key === mod.key)?.enabled ? 'on' : 'off'}`)
  } catch (error) {
    toast?.error(error.message || `Failed to update ${mod.label}`)
    redraw.value++
    emit('failed')
  } finally {
    saving.value = null
  }
}
</script>

<style scoped>
.module-card { padding: 16px; background: var(--bg-app); border-radius: var(--radius-sm); margin-bottom: 12px; }
.module-row { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: 12px 16px; }
.module-row > div { flex: 1 1 240px; }
h4 { font-size: 14px; font-weight: 600; margin: 0 0 2px; }
p { font-size: 12px; color: var(--text-muted); margin: 0; }
.module-select { min-width: 190px; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; background: white; }
.module-state { margin-left: 8px; padding: 1px 8px; border-radius: 10px; font-size: 11px; font-weight: 600; vertical-align: middle; }
.module-state.on { background: #dcfce7; color: #166534; }
.module-state.off { background: #f1f5f9; color: #475569; }
.module-source { margin-top: 6px; }
.module-effects { margin-top: 12px; padding: 10px 12px; border-radius: 6px; background: #f8fafc; font-size: 12px; color: var(--text-secondary, #475569); }
.effects-title { font-weight: 600; }
.module-effects ul { margin: 6px 0 0 18px; padding: 0; }
</style>
