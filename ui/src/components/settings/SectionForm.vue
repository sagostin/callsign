<template>
  <p v-if="loading" class="form-page-loading" role="status">Loading…</p>
  <div v-else-if="loadError" class="sf-failed" role="alert">
    <p>These settings couldn't be loaded: {{ loadError }}</p>
    <button type="button" class="btn btn-secondary" @click="emit('retry')">Try again</button>
  </div>
  <form v-else class="cs-form sf" novalidate @submit.prevent="emit('save')">
    <slot />
    <footer class="form-page-footer">
      <div class="form-page-status" aria-live="polite">
        <span v-if="error" class="form-page-error" role="alert">{{ error }}</span>
        <span v-else-if="errorCount" class="form-page-error">
          {{ errorCount === 1 ? '1 field needs attention' : `${errorCount} fields need attention` }}
        </span>
        <span v-else-if="dirty" class="form-page-dirty">Unsaved changes</span>
        <span v-else-if="saved" class="form-page-dirty">Saved</span>
      </div>
      <button v-if="dirty" type="button" class="btn btn-secondary" :disabled="saving" @click="emit('undo')">Undo changes</button>
      <button type="submit" class="btn btn-primary" :disabled="saving || !dirty">{{ saving ? 'Saving…' : 'Save changes' }}</button>
    </footer>
  </form>
</template>

<script setup>
// One settings section with its own Save, inside a SettingsLayout. Until its
// values have loaded there is nothing to save, so a failed load can't
// overwrite them with blanks.
defineProps({
  loading: { type: Boolean, default: false },
  loadError: { type: String, default: '' },
  saving: { type: Boolean, default: false },
  saved: { type: Boolean, default: false },
  dirty: { type: Boolean, default: false },
  error: { type: String, default: '' },
  errorCount: { type: Number, default: 0 },
})
const emit = defineEmits(['save', 'undo', 'retry'])
</script>

<style scoped>
.sf { display: flex; flex-direction: column; gap: var(--spacing-5); }
.sf-failed { display: flex; flex-direction: column; align-items: flex-start; gap: var(--spacing-3); font-size: var(--text-sm); color: var(--text-primary); }
.sf-failed p { margin: 0; }
</style>
