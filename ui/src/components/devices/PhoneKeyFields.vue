<template>
  <template v-if="line.line_type === 'blf'">
    <FormField label="Lamp shows" :for="`${id}-lamp`">
      <select :id="`${id}-lamp`" :value="lampKind(line)" class="input-field" @change="setLamp(line, $event.target.value, '')">
        <option v-for="k in LAMPS" :key="k.value" :value="k.value">{{ k.label }}</option>
      </select>
    </FormField>
    <FormField :label="info.target" :for="`${id}-watch`" :name="name" :error="error" :optional="mayBeOwn"
      :hint="mayBeOwn ? `Leave empty for each phone's own extension. ${info.hint}` : info.hint">
      <input :id="`${id}-watch`" :value="lampTarget(line)" type="text" class="input-field"
        :placeholder="mayBeOwn ? 'The phone\'s own' : info.placeholder" @input="setLamp(line, lampKind(line), $event.target.value)">
    </FormField>
  </template>
  <FormField v-else label="Number to dial" :for="`${id}-dial`" :name="name" :error="error">
    <input :id="`${id}-dial`" v-model.trim="line.speed_dial" type="text" class="input-field" placeholder="102">
  </FormField>
</template>

<script setup>
import { computed } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import { LAMPS, lampKind, lampInfo, lampTarget, setLamp } from '@/services/phoneKeys'

// What a busy lamp or speed dial key does. `line` is a row of the form's
// data and is edited in place. `shared`: it goes to a whole profile.
const props = defineProps({
  line: { type: Object, required: true },
  id: { type: String, required: true },
  name: { type: String, default: '' },
  error: { type: String, default: '' },
  shared: { type: Boolean, default: false },
})
const info = computed(() => lampInfo(props.line))
const mayBeOwn = computed(() => props.shared && !!info.value.own)
</script>
