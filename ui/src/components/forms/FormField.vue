<template>
  <div
    class="ff"
    :class="{ 'ff--full': full, 'ff--invalid': !!error }"
    :data-field="name || undefined"
  >
    <label v-if="label" class="ff-label" :for="$props.for || undefined">
      {{ label }}<span v-if="required" class="ff-req" aria-hidden="true"> *</span>
      <span v-else-if="optional" class="ff-opt">optional</span>
    </label>
    <slot />
    <p v-if="error" class="ff-error" role="alert">{{ error }}</p>
    <p v-else-if="hint || $slots.hint" class="ff-hint"><slot name="hint">{{ hint }}</slot></p>
  </div>
</template>

<script setup>
// One labelled control: label (with required/optional marker), the control in
// the default slot, then either its error or its help text.
//
//   <FormField label="Extension" for="cf-ext" name="extension" required
//     hint="Calls to this number follow the active state." :error="errors.extension">
//     <input id="cf-ext" v-model="form.extension" class="input-field" />
//   </FormField>
//
// Inside a FormSection's grid a field takes one column; `full` spans the row.
defineProps({
  label: { type: String, default: '' },
  for: { type: String, default: '' },
  // Key used by useFormErrors().validate() to focus the first bad field.
  name: { type: String, default: '' },
  hint: { type: String, default: '' },
  error: { type: String, default: '' },
  required: { type: Boolean, default: false },
  optional: { type: Boolean, default: false },
  full: { type: Boolean, default: false },
})
</script>

