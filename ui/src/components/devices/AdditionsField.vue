<template>
  <FormField :label="label" :for="id" :name="name" :error="error" :hint="hint" optional full>
    <textarea :id="id" :value="modelValue" class="input-field mono additions" :rows="rows" spellcheck="false" autocapitalize="off" autocomplete="off"
      :placeholder="placeholder || (each ? 'port_{{.Port}}_user = {{.UserID}}' : 'setting_name = value')" @input="$emit('update:modelValue', $event.target.value)"></textarea>
    <details class="help">
      <summary>How to write these</summary>
      <p>One <code>name = value</code> per line, with the names the maker uses, such as <code>P2</code> or <code>account.1.label</code>. A setting the template has already gets your value; any other is added. Lines starting with <code>#</code> are left out.</p>
      <p>These are filled in for you:</p>
      <ul>
        <template v-if="each">
          <li><code v-pre>{{.Port}}</code> the port or line, from 1. <code v-pre>{{.Index}}</code> the same from 0, and <code v-pre>{{add 1000 .Port}}</code> for makers who number their settings</li>
          <li><code v-pre>{{.UserID}}</code>, <code v-pre>{{.AuthUser}}</code>, <code v-pre>{{.Password}}</code> how its extension signs in</li>
          <li><code v-pre>{{.Extension}}</code>, <code v-pre>{{.DisplayName}}</code>, <code v-pre>{{.Label}}</code> its extension's number and names</li>
          <li><code v-pre>{{if .Used}}…{{end}}</code> only with an extension on it. A port with none has these empty</li>
        </template>
        <li><code v-pre>{{.Server}}</code>, <code v-pre>{{.ServerPort}}</code>, <code v-pre>{{.Transport}}</code>, <code v-pre>{{.Domain}}</code>, <code v-pre>{{.OutboundProxy}}</code> where it connects</li>
        <li><code v-pre>{{.MAC}}</code>, <code v-pre>{{.Model}}</code>, <code v-pre>{{.DeviceName}}</code> the device</li>
      </ul>
    </details>
  </FormField>
</template>

<script setup>
import FormField from '@/components/forms/FormField.vue'
// Settings an admin adds to a settings file (models/device_additions.go).
// `each` are those repeated for every port or line.
defineProps({
  modelValue: { type: String, default: '' },
  id: { type: String, required: true },
  name: { type: String, default: '' },
  label: { type: String, required: true },
  hint: { type: String, default: '' },
  error: { type: String, default: '' },
  placeholder: { type: String, default: '' },
  rows: { type: Number, default: 4 },
  each: { type: Boolean, default: false },
})
defineEmits(['update:modelValue'])
</script>

<style scoped>
textarea.additions.input-field.mono { font-family: var(--font-mono, ui-monospace, monospace); font-size: var(--text-xs); line-height: 1.5; resize: vertical; white-space: pre; overflow-x: auto; }
.help { margin-top: 6px; font-size: var(--text-xs); color: var(--text-secondary); line-height: 1.5; }
.help summary { cursor: pointer; color: var(--primary-color); width: fit-content; }
.help p { margin: 8px 0; }
.help ul { margin: 0; padding-left: 18px; }
.help li { margin: 4px 0; }
.help code { background: var(--bg-hover); padding: 1px 4px; border-radius: 3px; overflow-wrap: anywhere; }
</style>
