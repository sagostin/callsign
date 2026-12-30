<!-- A tenant's capability modules, with their Save button. -->
<template>
<SectionForm :saving="saving" :saved="saved" :dirty="dirty" :error="error" @save="submit" @undo="undo">
  <FormSection :title="title" :description="description">
  <div v-for="mod in modules" :key="mod.key" class="module-card">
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
        :value="choice(mod)"
        :disabled="saving"
        :aria-label="`${mod.label} setting`"
        @change="pick(mod, $event.target.value)"
      >
        <option value="inherit">Plan default ({{ inherited(mod) ? 'on' : 'off' }})</option>
        <option value="on" :disabled="!mod.allowed_by_plan">On{{ mod.allowed_by_plan ? '' : ' (not in plan)' }}</option>
        <option value="off">Off</option>
      </select>
    </div>
    <div v-if="!willBeOn(mod) && mod.effects?.length" class="module-effects">
      <span class="effects-title">While it's off:</span>
      <ul>
        <li v-for="e in mod.effects" :key="e">{{ e }}</li>
      </ul>
    </div>
  </div>
  </FormSection>
</SectionForm>
</template>

<script setup>
import SectionForm from './SectionForm.vue'
import FormSection from '@/components/forms/FormSection.vue'
import { useUnsavedChanges } from '@/composables/useForm'
import { askFirst } from '@/composables/useAsk'
import { ref } from 'vue'

const props = defineProps({
  title: { type: String, required: true },
  description: { type: String, default: '' },
  modules: { type: Array, required: true },
  save: { type: Function, required: true }, // (key, true | false | null) => response with the new list
})
const emit = defineEmits(['update'])

const saving = ref(false)
const saved = ref(false)
const error = ref('')
const drafts = ref({}) // module → 'inherit', 'on' or 'off', until saved

const stored = (mod) => (mod.override === null || mod.override === undefined ? 'inherit' : mod.override ? 'on' : 'off')
const choice = (mod) => drafts.value[mod.key] ?? stored(mod)
const willBeOn = (mod) => {
  const c = drafts.value[mod.key]
  return !c ? mod.enabled : c === 'inherit' ? inherited(mod) : c === 'on'
}
const { dirty } = useUnsavedChanges(drafts, { sections: true })
function pick(mod, value) {
  const { [mod.key]: _, ...rest } = drafts.value
  drafts.value = value === stored(mod) ? rest : { ...rest, [mod.key]: value }
}
const undo = () => { drafts.value = {}; error.value = '' }

// What the module would be without the tenant's own setting.
const inherited = (mod) => mod.plan_value ?? mod.default

function sourceText(mod) {
  if (!mod.allowed_by_plan) return "Not included in this tenant's plan. A system admin can change the plan."
  if (mod.source === 'tenant') return `Set for this tenant (the plan default is ${inherited(mod) ? 'on' : 'off'}).`
  if (mod.source === 'profile') return "Following the tenant's plan."
  return 'Following the system default.'
}

async function submit() {
  if (saving.value) return
  error.value = ''
  saved.value = false
  const todo = props.modules.filter((m) => drafts.value[m.key])
  const off = todo.filter((m) => m.enabled && !willBeOn(m))
  const effects = off.flatMap((m) => (m.effects || []).map((e) => '• ' + e)).join('\n')
  if (off.length && !(await askFirst(`Turn off ${off.map((m) => m.label).join(', ')} for this tenant?\n\n${effects}\n\nExisting data (mailboxes, messages) is kept.`, 'Turn off'))) return
  saving.value = true
  try {
    for (const mod of todo) {
      const c = drafts.value[mod.key]
      try {
        const res = await props.save(mod.key, c === 'inherit' ? null : c === 'on')
        emit('update', Array.isArray(res.data) ? res.data : [])
      } catch (e) {
        throw new Error(`${mod.label}: ${e.message || "it couldn't be saved"}`)
      }
      const { [mod.key]: _, ...rest } = drafts.value
      drafts.value = rest
    }
    saved.value = true
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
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
