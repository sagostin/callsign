<template>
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
    <button type="submit" class="btn btn-primary" :disabled="saving || !dirty" @click="emit('save', $event)">{{ saving ? 'Saving…' : 'Save changes' }}</button>
  </footer>
</template>

<script setup>
// The foot of a form that stays open after saving. In a <form> its button
// submits it; elsewhere listen for @save.
defineProps({
  saving: { type: Boolean, default: false },
  saved: { type: Boolean, default: false },
  dirty: { type: Boolean, default: false },
  error: { type: String, default: '' },
  errorCount: { type: Number, default: 0 },
})
const emit = defineEmits(['save', 'undo'])
</script>
