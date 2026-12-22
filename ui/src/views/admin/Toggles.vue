<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Toggles</h2>
      <p class="text-muted text-sm">Toggle between two routing modes by dialing an extension or feature code.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="openCreate">+ New Toggle</button>
    </div>
  </div>


  <div v-if="listError" class="list-error" role="alert">{{ listError }}</div>

  <div v-if="loading && !toggles.length" class="list-empty">Loading toggles…</div>
  <div v-else-if="!toggles.length && !listError" class="list-empty">
    <p>No toggles yet.</p>
    <p class="text-muted text-sm">A toggle sends calls to one destination or another, e.g. day and night routing, and is switched by dialing a code.</p>
    <button class="btn-primary" @click="openCreate">+ New Toggle</button>
  </div>

  <!-- Toggles List -->
  <div v-else class="toggles-grid">
    <div class="toggle-card" v-for="toggle in mappedToggles" :key="toggle.id" :class="{ 'mode-a': toggle.status === 'A', 'mode-b': toggle.status === 'B' }">
      <div class="toggle-header">
        <div class="toggle-icon" :class="toggle.status === 'A' ? 'mode-a' : 'mode-b'">
          <ToggleRightIcon v-if="toggle.status === 'A'" class="icon-md" />
          <ToggleLeftIcon v-else class="icon-md" />
        </div>
        <div class="toggle-info">
          <h4>{{ toggle.name }}</h4>
          <div class="toggle-codes">
            <span class="code-badge ext">{{ toggle.extension }}</span>
          </div>
        </div>
        <div class="toggle-switch" @click="flipToggle(toggle)">
          <div class="switch-track" :class="{ 'active': toggle.currentState > 0 }">
            <span class="switch-label">{{ toggle.currentLabel }}</span>
            <span class="switch-state">{{ toggle.currentState + 1 }}/{{ toggle.stateCount }}</span>
          </div>
        </div>
      </div>


      <p class="toggle-desc">{{ toggle.description }}</p>

      <div class="toggle-modes">
        <div 
          class="mode-row" 
          v-for="(dest, i) in toggle.destinations" 
          :key="i"
          :class="{ active: toggle.currentState === i }"
        >
          <div class="mode-indicator">{{ String.fromCharCode(65 + i) }}</div>
          <div class="mode-content">
            <span class="mode-label">{{ dest.label || `State ${i + 1}` }}</span>
            <span class="mode-dest">→ {{ describeDestination(dest.dest_type, dest.dest_value) || '-' }}</span>
          </div>
          <VolumeIcon v-if="dest.sound" class="icon-sm sound-icon" />
        </div>
      </div>


      <div class="toggle-footer">
        <span class="toggle-meta">Last changed: {{ toggle.lastChanged }}</span>
        <div class="toggle-actions">
          <button class="btn-link" @click="editToggle(toggle)">Edit</button>
          <button class="btn-link text-bad" @click="deleteToggle(toggle)">Delete</button>
        </div>
      </div>
    </div>
  </div>

  <!-- Add/Edit Modal -->
  <div class="modal-overlay" v-if="showModal" @click.self="closeModal">
    <div class="modal modal-lg cs-form" role="dialog" aria-modal="true" aria-labelledby="toggle-modal-title" @keydown.esc="closeModal">
      <div class="modal-header">
        <div>
          <h3 id="toggle-modal-title" class="modal-title">{{ editingToggle ? `Edit ${editingToggle.name}` : 'New Toggle' }}</h3>
          <p class="modal-subtitle">A number whose calls go to one of two or more destinations, switched by dialing a code or from this page.</p>
        </div>
        <button type="button" class="btn-icon" aria-label="Close" @click="closeModal"><XIcon class="icon-sm" /></button>
      </div>

      <div class="modal-body toggle-form">
        <FormSection flush title="Details">
          <FormField label="Name" for="tg-name" name="name" required :error="errors.name">
            <input id="tg-name" v-model="form.name" class="input-field" placeholder="Day/Night Mode" autocomplete="off">
          </FormField>
          <FormField label="Extension" for="tg-ext" name="extension" required :error="errors.extension"
            hint="Route calls here (e.g. from a number or IVR); they follow the active state.">
            <input id="tg-ext" v-model="form.extension" class="input-field mono" inputmode="numeric" placeholder="30" autocomplete="off">
          </FormField>
          <FormField label="Toggle code" for="tg-fc" name="feature_code" optional :error="errors.feature_code"
            hint="Another code that picks this toggle when switching it from a phone.">
            <input id="tg-fc" v-model="form.feature_code" class="input-field mono" placeholder="*30" autocomplete="off">
          </FormField>
          <FormField label="Description" for="tg-desc" optional>
            <input id="tg-desc" v-model="form.description" class="input-field" placeholder="Office hours routing">
          </FormField>
          <label class="form-check">
            <input type="checkbox" v-model="form.enabled">
            <span class="form-check-text">
              <span class="form-check-title">Enabled</span>
              <span class="form-check-desc">When off, calls to the extension aren't answered by this toggle.</span>
            </span>
          </label>
        </FormSection>

        <FormSection flush columns="1" title="States"
          description="Calls go to the active state. Switching moves to the next state, wrapping round to the first; the first state is announced as day mode, the others as night mode.">
          <CallFlowStates
            :states="form.destinations"
            :errors="errors"
            :current-state="editingToggle ? editingToggle.currentState : null"
            :exclude="editingToggle ? { type: 'call_flow', value: editingToggle.extension, id: editingToggle.id } : null"
            id-prefix="tg"
          />
        </FormSection>
      </div>

      <div class="modal-footer">
        <span class="modal-status" aria-live="polite">
          <span v-if="saveError" class="text-bad" role="alert">{{ saveError }}</span>
          <span v-else-if="errorCount" class="text-bad">{{ errorCount === 1 ? '1 field needs attention' : `${errorCount} fields need attention` }}</span>
        </span>
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="closeModal">Cancel</button>
        <button type="button" class="btn btn-primary" :disabled="saving" @click="saveToggle">
          {{ saving ? 'Saving…' : (editingToggle ? 'Save Changes' : 'Create Toggle') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, computed } from 'vue'
import {
  ToggleLeft as ToggleLeftIcon, ToggleRight as ToggleRightIcon, X as XIcon,
  Volume2 as VolumeIcon
} from 'lucide-vue-next'
import { togglesAPI } from '../../services/api'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import CallFlowStates from '../../components/common/CallFlowStates.vue'
import { useDestinations } from '../../services/destinations'
import { useUnsavedChanges, useFormErrors } from '../../composables/useForm'
import { defaultCallFlowStates, callFlowErrors } from '../../composables/callFlowForm'

const { describeDestination, usedByText, findType, refresh: refreshDestinations } = useDestinations()

const showModal = ref(false)
const editingToggle = ref(null)
const loading = ref(false)
const saving = ref(false)
const listError = ref(null)
const saveError = ref(null)
const toggles = ref([])

const blankForm = () => ({
  name: '', extension: '', feature_code: '', description: '',
  destinations: defaultCallFlowStates(),
  enabled: true
})
const form = ref(blankForm())

const { markClean, confirmDiscard } = useUnsavedChanges(() => (showModal.value ? form.value : null))
const { errors, count: errorCount, validate, reset: resetErrors } = useFormErrors(() => callFlowErrors(form.value, findType))

// Map backend CallFlow model to UI format
const mappedToggles = computed(() => toggles.value.map(t => {
  const dests = t.destinations || []
  const currentDest = dests[t.current_state] || dests[0] || {}
  return {
    ...t,
    status: t.current_state === 0 ? 'A' : String.fromCharCode(65 + t.current_state), // A, B, C...
    currentState: t.current_state || 0,
    featureCode: t.feature_code,
    currentLabel: currentDest.label || `State ${(t.current_state || 0) + 1}`,
    stateCount: dests.length,
    destinations: dests,
    lastChanged: t.updated_at ? new Date(t.updated_at).toLocaleDateString() : 'Unknown'
  }
}))

onMounted(() => loadToggles())

async function loadToggles() {
  loading.value = true
  listError.value = null
  try {
    const response = await togglesAPI.list()
    toggles.value = response.data || []
  } catch (e) {
    listError.value = 'Failed to load toggles'
    console.error(e)
  } finally {
    loading.value = false
  }
}

async function flipToggle(toggle) {
  listError.value = null
  try {
    await togglesAPI.toggle(toggle.id)
    await loadToggles()
  } catch (e) {
    listError.value = `Failed to switch "${toggle.name}"`
    console.error(e)
  }
}

function openModal(toggle, values) {
  editingToggle.value = toggle
  form.value = values
  saveError.value = null
  resetErrors()
  showModal.value = true
  markClean()
}

const openCreate = () => openModal(null, blankForm())

const editToggle = (toggle) => {
  // Clone destinations so edits don't touch the list until saved
  const dests = (toggle.destinations || []).map(d => ({
    label: d.label || '', dest_type: d.dest_type || 'extension', dest_value: d.dest_value || '', sound: d.sound || ''
  }))
  openModal(toggle, {
    name: toggle.name,
    extension: toggle.extension,
    feature_code: toggle.feature_code || '',
    description: toggle.description || '',
    destinations: dests.length >= 2 ? dests : defaultCallFlowStates(),
    enabled: toggle.enabled !== false
  })
}

function closeModal(force = false) {
  if (force !== true && !confirmDiscard()) return
  showModal.value = false
  editingToggle.value = null
  saveError.value = null
  form.value = blankForm()
  markClean()
}

async function saveToggle() {
  saveError.value = null
  if (!validate()) return
  saving.value = true
  try {
    const payload = {
      name: form.value.name,
      extension: form.value.extension,
      feature_code: form.value.feature_code,
      description: form.value.description,
      destinations: form.value.destinations,
      enabled: form.value.enabled
    }

    if (editingToggle.value) {
      await togglesAPI.update(editingToggle.value.id, payload)
    } else {
      await togglesAPI.create(payload)
    }
    await loadToggles()
    refreshDestinations()
    closeModal(true)
  } catch (e) {
    saveError.value = e.message || e.response?.data?.error || 'Failed to save toggle'
    console.error(e)
  } finally {
    saving.value = false
  }
}

async function deleteToggle(toggle) {
  const usage = await usedByText('call_flow', toggle.extension || toggle.id)
  if (!confirm(`Delete "${toggle.name}"?${usage ? `\n\n${usage}` : ''}`)) return
  listError.value = null
  try {
    await togglesAPI.delete(toggle.id)
    await loadToggles()
    refreshDestinations()
  } catch (e) {
    listError.value = 'Failed to delete toggle'
    console.error(e)
  }
}
</script>



<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-actions { display: flex; gap: 8px; }

.stats-row { display: grid; grid-template-columns: repeat(2, 1fr); gap: 16px; margin-bottom: var(--spacing-lg); max-width: 400px; }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-icon { width: 40px; height: 40px; border-radius: 8px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.mode-a { background: #dbeafe; color: #2563eb; }
.stat-icon.mode-b { background: #fef3c7; color: #b45309; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 20px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 12px; color: var(--text-muted); }

.toggles-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(380px, 1fr)); gap: 16px; }

.toggle-card { background: white; border: 2px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; transition: all 0.2s; }
.toggle-card.mode-a { border-color: #3b82f6; background: linear-gradient(135deg, #eff6ff 0%, white 50%); }
.toggle-card.mode-b { border-color: #f59e0b; background: linear-gradient(135deg, #fffbeb 0%, white 50%); }

.toggle-header { display: flex; align-items: center; gap: 12px; margin-bottom: 8px; }
.toggle-icon { width: 40px; height: 40px; border-radius: 8px; display: flex; align-items: center; justify-content: center; }
.toggle-icon.mode-a { background: #dbeafe; color: #2563eb; }
.toggle-icon.mode-b { background: #fef3c7; color: #b45309; }
.icon-md { width: 20px; height: 20px; }
.toggle-info { flex: 1; }
.toggle-info h4 { font-size: 14px; font-weight: 600; margin: 0 0 4px 0; }
.toggle-codes { display: flex; gap: 6px; }
.code-badge { font-size: 10px; padding: 2px 6px; border-radius: 4px; font-family: monospace; font-weight: 600; }
.code-badge.ext { background: #f0fdf4; color: #16a34a; }
.code-badge.feature { background: #faf5ff; color: #9333ea; }

.toggle-switch { cursor: pointer; }
.switch-track { min-width: 80px; height: 28px; background: linear-gradient(90deg, #3b82f6, #60a5fa); border-radius: 14px; position: relative; display: flex; align-items: center; justify-content: space-between; padding: 0 10px; transition: background 0.3s; }
.switch-track.active { background: linear-gradient(90deg, #f59e0b, #fbbf24); }
.switch-label { font-size: 10px; font-weight: 700; color: white; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 60px; }
.switch-state { font-size: 9px; font-weight: 600; color: rgba(255,255,255,0.8); background: rgba(0,0,0,0.15); padding: 2px 5px; border-radius: 8px; }


.toggle-desc { font-size: 12px; color: var(--text-muted); margin: 0 0 12px 0; }

.toggle-modes { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
.mode-row { display: flex; align-items: center; gap: 10px; padding: 8px 10px; background: var(--bg-app); border-radius: var(--radius-sm); border: 1px solid transparent; transition: all 0.2s; }
.mode-row.active { background: white; border-color: var(--border-color); box-shadow: var(--shadow-sm); }
.mode-indicator { width: 22px; height: 22px; border-radius: 4px; display: flex; align-items: center; justify-content: center; font-size: 11px; font-weight: 700; background: #e2e8f0; color: #64748b; }
.mode-row.active .mode-indicator { background: #3b82f6; color: white; }
.mode-content { flex: 1; display: flex; flex-direction: column; }
.mode-label { font-size: 12px; font-weight: 600; color: var(--text-primary); }
.mode-dest { font-size: 11px; color: var(--text-muted); }
.sound-icon { color: #8b5cf6; }
.icon-sm { width: 14px; height: 14px; }

.toggle-footer { display: flex; justify-content: space-between; align-items: center; padding-top: 12px; border-top: 1px solid var(--border-color); }
.toggle-meta { font-size: 10px; color: var(--text-muted); }
.toggle-actions { display: flex; gap: 8px; }

/* Modal (frame from the global .modal styles; fields from forms.css) */
.modal-subtitle { margin: 4px 0 0; font-size: var(--text-sm); color: var(--text-muted); }
.toggle-form { display: flex; flex-direction: column; gap: var(--spacing-6); }
.modal-status { margin-right: auto; font-size: var(--text-sm); }

.list-error { margin-bottom: 16px; padding: 10px 14px; border-radius: var(--radius-sm); background: var(--status-bad-subtle); color: var(--status-bad); font-size: var(--text-sm); }
.list-empty { padding: 48px 16px; text-align: center; border: 1px dashed var(--border-color); border-radius: var(--radius-md); background: white; display: flex; flex-direction: column; align-items: center; gap: 8px; }
.list-empty p { margin: 0; }

.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; cursor: pointer; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 11px; cursor: pointer; font-weight: 500; }
.text-bad { color: var(--status-bad); }
</style>
