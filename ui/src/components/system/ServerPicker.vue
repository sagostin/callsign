<template>
  <label v-if="servers.length" class="server-picker">
    <span>Server</span>
    <select v-model="server">
      <option v-for="s in servers" :key="s.name" :value="s.name">{{ s.name }}{{ s.state === 'working' ? '' : ' (not running)' }}</option>
    </select>
  </label>
</template>

<script setup>
// Which server a page shows; nothing when one works alone. See useServerChoice.
defineProps({ servers: { type: Array, required: true } })
const server = defineModel({ type: String, required: true })
</script>

<style scoped>
.server-picker { display: inline-flex; align-items: center; gap: 8px; margin: 0; }
.server-picker span { font-size: 13px; font-weight: 500; text-transform: none; letter-spacing: normal; color: var(--text-primary); }
.server-picker select {
  max-width: 220px; height: 34px; padding: 0 10px; font-size: 13px; color: var(--text-primary);
  background: var(--bg-card, white); border: 1px solid var(--border-color); border-radius: var(--radius-sm);
}
</style>
