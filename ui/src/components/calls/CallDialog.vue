<template>
  <Teleport to="body">
    <div class="ch-overlay modal-overlay" @mousedown.self="close">
      <div ref="box" class="ch-dialog" :class="{ small }" role="dialog" aria-modal="true" :aria-label="title" tabindex="-1">
        <header>
          <h3>{{ title }}</h3>
          <button type="button" class="ch-icon" aria-label="Close" @click="close"><X /></button>
        </header>
        <div class="body"><slot /></div>
        <footer>
          <p v-if="error" class="ch-error" role="alert">{{ error }}</p>
          <button type="button" class="ch-btn" @click="close">Cancel</button>
          <button type="button" class="ch-btn primary" :disabled="saving" @click="emit('save')">{{ saving ? 'Saving…' : 'Save' }}</button>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { X } from 'lucide-vue-next'
import './calls.css'

const props = defineProps({
  title: { type: String, required: true },
  error: { type: String, default: '' },
  saving: { type: Boolean, default: false },
  small: { type: Boolean, default: false },
})
const emit = defineEmits(['close', 'save'])
const box = ref(null)
const close = () => { if (!props.saving) emit('close') }
const onKey = (e) => { if (e.key === 'Escape') close() }
onMounted(() => { box.value?.focus(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>
