<!-- Asks the question in useAsk. A native modal dialog: it is above any other,
     keeps focus inside, and gives it back when it closes. -->
<template>
  <!-- Esc must not reach the page's own dialogs below. -->
  <dialog ref="box" class="ask" :role="q?.label ? 'dialog' : 'alertdialog'" aria-labelledby="ask-title" :aria-describedby="q?.text ? 'ask-text' : null"
    @cancel.prevent="answer(null)" @close="answer(null)" @keydown.stop @keyup.stop>
    <form v-if="q" @submit.prevent="answer(q.label ? typed.trim() || null : true)">
      <h2 id="ask-title">{{ q.title }}</h2>
      <p v-if="q.text" id="ask-text">{{ q.text }}</p>
      <label v-if="q.label" class="ask-field">
        <span>{{ q.label }}</span>
        <input v-model="typed" class="ask-input" data-first />
      </label>
      <div class="ask-buttons">
        <button type="button" class="btn btn-secondary" :data-first="!q.label && q.danger ? '' : null" @click="answer(null)">{{ q.keep }}</button>
        <button type="submit" class="btn" :class="q.danger ? 'btn-danger' : 'btn-primary'" :disabled="!!q.label && !typed.trim()"
          :data-first="!q.label && !q.danger ? '' : null">{{ q.action }}</button>
      </div>
    </form>
  </dialog>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { question as q } from '@/composables/useAsk'

const box = ref(null)
const typed = ref('')
const route = useRoute()
const answer = (value) => q.value?.answer(value)

watch(q, (now) => {
  typed.value = ''
  if (!now) return box.value?.open && box.value.close()
  // Not in the event that asked: its Esc or Enter would answer the question.
  setTimeout(() => {
    if (q.value !== now || !box.value) return
    if (!box.value.open) box.value.showModal()
    box.value.querySelector('[data-first]')?.focus()
  })
})
// The page that asked is gone.
watch(() => route.fullPath, () => answer(null))
</script>

<style scoped>
.ask { width: 440px; max-width: calc(100vw - 32px); max-height: calc(100dvh - 32px); margin: auto; padding: 22px 24px 20px; border: none; border-radius: var(--radius-md, 8px); background: #fff; color: var(--text-primary); box-shadow: 0 20px 60px rgba(0, 0, 0, .25); overflow-y: auto; }
.ask::backdrop { background: rgba(0, 0, 0, .5); }
.ask h2 { margin: 0; font-size: 17px; font-weight: 600; line-height: 1.35; letter-spacing: normal; overflow-wrap: anywhere; }
.ask p { margin: 8px 0 0; font-size: 14px; line-height: 1.5; color: var(--text-muted); white-space: pre-line; overflow-wrap: anywhere; }
.ask-field { display: block; margin-top: 14px; font-size: 13px; font-weight: 500; }
.ask-input { display: block; width: 100%; box-sizing: border-box; margin-top: 6px; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: var(--radius-sm, 6px); font: inherit; font-size: 14px; font-weight: 400; }
.ask-buttons { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 10px; margin-top: 20px; }
</style>
