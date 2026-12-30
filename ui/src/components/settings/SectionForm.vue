<template>
  <p v-if="loading" class="form-page-loading" role="status">Loading…</p>
  <div v-else-if="loadError" class="sf-failed" role="alert">
    <p>These settings couldn't be loaded: {{ loadError }}</p>
    <button type="button" class="btn btn-secondary" @click="emit('retry')">Try again</button>
  </div>
  <form v-else class="cs-form sf" novalidate @submit.prevent="emit('save')">
    <slot />
    <SaveBar :saving="saving" :saved="saved" :dirty="dirty" :error="error" :error-count="errorCount" @undo="emit('undo')" />
  </form>
</template>

<script setup>
import SaveBar from '@/components/forms/SaveBar.vue'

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
