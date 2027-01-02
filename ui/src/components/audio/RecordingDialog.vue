<template>
  <Teleport to="body">
    <dialog ref="box" class="rd" :aria-labelledby="id" @cancel.prevent="form?.cancel()" @keydown.stop @keyup.stop>
      <RecordingForm ref="form" :api="api" start="text" use :send="send" :title="title" :heading-id="id" :placeholder="placeholder"
        @saved="(made) => emit('saved', made)" @close="emit('close')" />
    </dialog>
  </Teleport>
</template>

<script setup>
// Makes a recording where it's needed, from text at first. saved gives its
// id. With send it's saved by the page, such as a mailbox's greeting.
import { onMounted, ref } from 'vue'
import RecordingForm from './RecordingForm.vue'

defineProps({
  api: { type: Object, required: true },
  title: { type: String, default: '' },
  placeholder: { type: String, default: undefined },
  send: { type: Function, default: null },
})
const emit = defineEmits(['saved', 'close'])
const box = ref(null)
const form = ref(null)
const id = `rd-${Math.random().toString(36).slice(2, 9)}`
onMounted(() => {
  box.value.showModal()
  box.value.querySelector('textarea')?.focus()
})
</script>

<style scoped>
.rd { width: 620px; max-width: calc(100vw - 24px); max-height: calc(100dvh - 24px); margin: auto; padding: 0; border: none; border-radius: var(--radius-md); background: white; color: var(--text-primary); box-shadow: 0 20px 60px rgba(0, 0, 0, .25); overflow-y: auto; }
.rd::backdrop { background: rgba(0, 0, 0, .5); }
.rd :deep(.rec-form) { margin: 0; border: none; padding: 22px 24px; }
</style>
