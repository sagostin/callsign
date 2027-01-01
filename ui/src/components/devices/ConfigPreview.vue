<template>
  <div class="modal-overlay" @click.self="$emit('close')" @keydown.esc="$emit('close')">
    <div ref="box" class="modal cp" role="dialog" aria-modal="true" aria-label="Settings file" tabindex="-1">
      <div class="cp-head">
        <h3>Settings file</h3>
        <button type="button" class="btn btn-secondary" @click="$emit('close')">Close</button>
      </div>
      <p class="note">What this device would be given, from the template {{ preview.template }}. Sign-in passwords are hidden here.</p>

      <template v-if="preview.added.length">
        <h4>{{ preview.added.length }} extra setting{{ preview.added.length === 1 ? '' : 's' }}</h4>
        <div class="cp-list">
          <table>
            <tbody>
              <tr v-for="a in preview.added" :key="a.name">
                <td><code>{{ a.name }}</code></td>
                <td><code>{{ a.value || '(empty)' }}</code></td>
                <td>{{ FROM[a.from] }}<template v-if="a.port">, {{ gateway ? 'port' : 'line' }} {{ a.port }}</template></td>
                <td>{{ a.replaced ? "Changes the template's" : 'Added' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
      <p v-else class="note">No extra settings.</p>

      <h4>The file</h4>
      <div class="cp-file" tabindex="0"><div v-for="(l, i) in rows" :key="i" :class="{ mark: l.mark }">{{ l.text || ' ' }}</div></div>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
const props = defineProps({ preview: { type: Object, required: true }, gateway: Boolean })
defineEmits(['close'])
const FROM = { profile: 'Device profile', device: 'This device', extension: 'The extension, for this type', line: 'Its own' }
const box = ref(null)
onMounted(() => box.value?.focus())
// Lines with a setting that was added or changed.
const rows = computed(() => {
  const names = new Set(props.preview.added.map((a) => a.name.replace(/\[\d+\]$/, '')))
  return props.preview.config.split('\n').map((text) => ({
    text,
    mark: !/^\s*(#|<!--)/.test(text) && (text.match(/[A-Za-z_][\w.:-]*/g) || []).some((w) => names.has(w)),
  }))
})
</script>

<style scoped>
.cp { width: min(900px, calc(100vw - 32px)); max-width: none; max-height: calc(100dvh - 48px); overflow: auto; padding: 20px 24px 24px; text-align: left; }
.cp-head { display: flex; justify-content: space-between; align-items: center; }
.cp-head h3 { margin: 0; }
h4 { margin: 16px 0 8px; font-size: var(--text-sm); }
.note { margin: 8px 0 0; font-size: var(--text-sm); color: var(--text-secondary); }
.cp-list { max-height: 220px; overflow: auto; border: 1px solid var(--border-color); border-radius: var(--radius-sm); }
table { width: 100%; border-collapse: collapse; font-size: var(--text-xs); }
td { padding: 6px 10px; border-bottom: 1px solid var(--border-color); overflow-wrap: anywhere; }
.cp-file { max-height: 420px; overflow: auto; padding: 10px 0; background: var(--bg-hover); border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  font-family: var(--font-mono, ui-monospace, monospace); font-size: var(--text-xs); line-height: 1.5; white-space: pre; }
.cp-file div { padding: 0 12px; width: max-content; min-width: 100%; box-sizing: border-box; }
.cp-file .mark { background: var(--primary-light); }
</style>
