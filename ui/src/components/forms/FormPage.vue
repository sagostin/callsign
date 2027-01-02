<template>
  <div class="cs-form form-page" :class="{ 'form-page--wide': wide }">
    <header class="form-page-head">
      <div class="form-page-heading">
        <button v-if="backTo" type="button" class="form-page-back" @click="router.push(backTo)">
          <ChevronLeft aria-hidden="true" />{{ backLabel }}
        </button>
        <h2 class="form-page-title">{{ title }}</h2>
        <p v-if="subtitle" class="form-page-subtitle">{{ subtitle }}</p>
      </div>
      <div v-if="$slots['header-actions']" class="form-page-head-actions">
        <slot name="header-actions" />
      </div>
    </header>

    <div v-if="loading" class="form-page-loading" role="status">Loading…</div>

    <div v-else class="form-page-layout" :class="{ 'has-aside': !!$slots.aside }">
      <div class="form-page-main">
        <slot />
      </div>
      <aside v-if="$slots.aside" class="form-page-aside">
        <slot name="aside" />
      </aside>
    </div>

    <footer v-if="!loading" class="form-page-footer">
      <div class="form-page-status" aria-live="polite">
        <span v-if="error" class="form-page-error" role="alert">{{ error }}</span>
        <span v-else-if="errorCount" class="form-page-error">
          {{ errorCount === 1 ? '1 field needs attention' : `${errorCount} fields need attention` }}
        </span>
        <span v-else-if="dirty" class="form-page-dirty">Unsaved changes</span>
      </div>
      <slot name="footer-actions" />
      <button type="button" class="btn btn-secondary" :disabled="saving" @click="cancel">Cancel</button>
      <button type="button" class="btn btn-primary" :disabled="saving || disabled" @click="emit('save')">
        {{ saving ? savingLabel : saveLabel }}
      </button>
    </footer>
  </div>
</template>

<script setup>
// The frame every create/edit page shares: back link and title, the fields,
// then one footer (kept in view at the bottom of the window) with the save
// status, Cancel and Save. Pair with useUnsavedChanges / useFormErrors from
// @/composables/useForm.
//
//   <FormPage :title="isNew ? 'New Ring Group' : 'Edit Ring Group'" back-to="/admin/ring-groups"
//     back-label="Ring Groups" :saving="saving" :dirty="dirty" :error-count="errorCount"
//     :save-label="isNew ? 'Create Ring Group' : 'Save Changes'" @save="save">
//     <FormSection title="Details">…</FormSection>
//   </FormPage>
import { useRouter } from 'vue-router'
import { ChevronLeft } from 'lucide-vue-next'

const props = defineProps({
  title: { type: String, required: true },
  subtitle: { type: String, default: '' },
  backTo: { type: String, default: '' },
  backLabel: { type: String, default: 'Back' },
  // Where Cancel goes; defaults to backTo, else history back.
  cancelTo: { type: String, default: '' },
  loading: { type: Boolean, default: false },
  saving: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  dirty: { type: Boolean, default: false },
  error: { type: String, default: '' },
  errorCount: { type: Number, default: 0 },
  saveLabel: { type: String, default: 'Save Changes' },
  savingLabel: { type: String, default: 'Saving…' },
  wide: { type: Boolean, default: false },
})
const emit = defineEmits(['save'])
const router = useRouter()

function cancel() {
  const to = props.cancelTo || props.backTo
  if (to) router.push(to)
  else router.back()
}
</script>
