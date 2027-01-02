<template>
  <FormField v-if="inUse" label="Queue priority" :for="`${id}-priority`" :hint="hint">
    <select :id="`${id}-priority`" v-model="priority" class="input-field">
      <option value="">{{ unset }}</option>
      <option v-if="priority === 'normal' || !isDefault" value="normal">Normal</option>
      <option value="high">High</option>
      <option value="urgent">Urgent</option>
    </select>
  </FormField>
  <FormField v-if="inUse && (skills.length || skill)" label="Skill they need" :for="`${id}-skill`">
    <select :id="`${id}-skill`" v-model="skill" class="input-field">
      <option :value="null">{{ isDefault ? 'None' : unset }}</option>
      <option v-for="s in skills" :key="s.id" :value="s.id">{{ s.name }}</option>
      <option v-if="skill && !skills.some((s) => s.id === skill)" :value="skill">A skill that's gone</option>
    </select>
  </FormField>
</template>

<script setup>
// What callers are in a queue's line: how urgent, and the skill they need. On
// a number, a caller rule and a menu's steps and keys (models.QueueWants).
import { computed } from 'vue'
import FormField from '../forms/FormField.vue'
import { isModuleEnabled } from '@/services/modules'

const props = defineProps({
  id: { type: String, required: true },
  skills: { type: Array, default: () => [] },
  hint: { type: String, default: '' },
  // What nothing chosen means: "Normal" on a number, which comes first.
  unset: { type: String, default: 'Normal' },
})
const priority = defineModel('priority', { type: String, default: '' })
const skill = defineModel('skill', { type: Number, default: null })
const isDefault = computed(() => props.unset === 'Normal')
const inUse = computed(() => isModuleEnabled('call_center') || priority.value || skill.value)
</script>
