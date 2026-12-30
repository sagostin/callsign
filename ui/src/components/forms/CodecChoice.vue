<template>
  <div class="ff ff--full" role="group" aria-label="Codecs">
    <span class="ff-label">Codecs</span>
    <div class="codecs">
      <label v-for="c in CODECS" :key="c" class="codec">
        <input v-model="picked" type="checkbox" :value="c">
        <span>{{ c }}</span>
      </label>
    </div>
  </div>
</template>

<script setup>
// Which codecs a phone may use; the model is a list of names.
const CODECS = ['PCMU', 'PCMA', 'G722', 'G729', 'opus']
const picked = defineModel({ type: Array, required: true })
</script>

<style scoped>
.codecs { display: flex; flex-wrap: wrap; gap: 8px; }
.codec {
  display: flex; align-items: center; gap: 6px; padding: 6px 12px; cursor: pointer;
  border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); color: var(--text-primary);
}
.codec:has(input:checked) { border-color: var(--primary-color); background: var(--primary-subtle); }
.codec input { accent-color: var(--primary-color); margin: 0; }
</style>
