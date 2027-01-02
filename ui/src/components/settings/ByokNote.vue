<template>
  <div v-if="byok" class="byok">
    <p v-if="!byok.allowed" class="byok-off" role="status">
      This tenant's plan doesn't allow its own AI providers, so its calls use the system's. Any set up before stay
      here unused until the plan allows them; they can still be removed.
    </p>
    <p v-else-if="!byok.third_party" class="byok-off" role="status">
      This tenant's calls stay on our own servers, so its own {{ noun }}s aren't used.
    </p>
    <p class="byok-text">
      Use your own {{ noun }} account: its API key is stored encrypted, and its use doesn't count against your plan.
      <template v-if="kind === 'voice'" />
      <template v-else-if="system">Without one in use, this tenant uses {{ system.name }} ({{ system.destination }}).</template>
      <template v-else>No system {{ noun }} is set up, so summaries and transcripts need one of your own.</template>
    </p>
  </div>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  // The list response's byok: { allowed, third_party, system_speech, system_model }.
  byok: { type: Object, default: null },
  kind: { type: String, default: 'model' }, // speech | voice | model
})
const noun = computed(() => ({ speech: 'speech provider', voice: 'voice provider' }[props.kind] || 'language model'))
const system = computed(() => (props.kind === 'speech' ? props.byok?.system_speech : props.byok?.system_model))
</script>

<style scoped>
.byok { display: flex; flex-direction: column; gap: 8px; }
.byok-text { margin: 0; font-size: 13px; color: var(--text-secondary); max-width: 72ch; }
.byok-off {
  margin: 0; padding: 8px 12px; border-radius: 6px; font-size: 13px; max-width: 72ch;
  background: #fffbeb; border: 1px solid #fde68a; color: #92400e;
}
</style>
