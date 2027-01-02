<!-- The note of the softphone's call, while it goes on and after it. -->
<script setup>
import { callNote, closeCallNote } from '@/services/callNote'
import CallNoteForm from '@/components/calls/CallNoteForm.vue'

const done = async () => {
  if (await callNote.draft.save()) closeCallNote()
}
</script>

<template>
  <section class="live-note" aria-labelledby="live-note">
    <h2 id="live-note">{{ callNote.live ? 'This call' : `Your call with ${callNote.with || 'them'}` }}</h2>
    <CallNoteForm :draft="callNote.draft" :results="callNote.results">
      <button v-if="!callNote.live" type="button" class="btn-link" :disabled="callNote.draft.busy" @click="done">Done</button>
    </CallNoteForm>
  </section>
</template>

<style scoped>
.live-note { padding: 16px 20px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
h2 { margin: 0 0 12px; font-size: 15px; font-weight: 600; }
@media (max-width: 768px) { .live-note { padding: 12px 16px; } }
</style>
