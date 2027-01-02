<template>
  <label class="form-check">
    <input v-model="survey.on" type="checkbox">
    <span class="form-check-text"><span class="form-check-title">Ask callers a few questions after the agent hangs up</span></span>
  </label>
  <template v-if="survey.on">
    <ol class="questions">
      <li v-for="(q, i) in survey.questions" :key="q.key">
        <div class="head">
          <FormField :label="`Question ${i + 1}, as reports show it`" :for="`sv-name-${q.key}`">
            <input :id="`sv-name-${q.key}`" v-model="q.name" class="input-field" maxlength="40" placeholder="Helpfulness">
          </FormField>
          <button v-if="survey.questions.length > 1" type="button" class="btn-link" @click="survey.questions.splice(i, 1)">Remove</button>
        </div>
        <FormField label="What callers hear" :for="`sv-text-${q.key}`">
          <textarea v-if="!q.recorded" :id="`sv-text-${q.key}`" v-model="q.text" class="input-field" rows="2" maxlength="300" placeholder="How well did we help you today? Press a key from 1, not at all, to 5, very well."></textarea>
          <AudioPicker v-else v-model="q.sound" :label="`Recording of question ${i + 1}`" empty-label="Choose a recording…" />
        </FormField>
        <label class="form-check">
          <input v-model="q.recorded" type="checkbox">
          <span class="form-check-text"><span class="form-check-title">Play a recording instead of reading the text</span></span>
        </label>
      </li>
    </ol>
    <button v-if="survey.questions.length < 3" type="button" class="btn-secondary add" @click="survey.questions.push(newQuestion())">Add a question</button>
    <FormField label="Don't ask anyone again for (days)" for="sv-days" name="survey_days" :error="error"
      hint="Counts for all your queues. Callers who hide their number are never asked.">
      <input id="sv-days" v-model.number="survey.days" type="number" class="input-field" min="1" max="365">
    </FormField>
  </template>
</template>

<script setup>
// The survey after a queue's calls. The parent holds it, made by
// surveyFromServer and sent back with surveyToServer (services/queueSurvey.js).
import { watch } from 'vue'
import FormField from '../forms/FormField.vue'
import AudioPicker from '../flow/AudioPicker.vue'
import { newQuestion } from '@/services/queueSurvey'

defineProps({ error: { type: String, default: '' } })
const survey = defineModel({ type: Object, required: true })
watch(() => survey.value.on, (on) => {
  if (on && !survey.value.questions.length) survey.value.questions.push(newQuestion())
})
</script>

<style scoped>
.questions { grid-column: 1 / -1; margin: 0; padding: 0; list-style: none; }
.questions li { display: flex; flex-direction: column; gap: 12px; padding: 16px 0; border-bottom: 1px solid var(--border-color); }
.questions li:first-child { padding-top: 0; }
.head { display: flex; align-items: flex-end; gap: 12px; }
.head > :first-child { flex: 1; min-width: 0; }
.head .btn-link { padding: 8px 0; }
.add { grid-column: 1 / -1; justify-self: start; }
textarea { resize: vertical; }
</style>
