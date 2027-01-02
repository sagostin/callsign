<template>
  <div class="stat-card" :class="variant">
    <span class="stat-label">{{ label }}</span>
    <span class="stat-value">{{ isLoading ? '–' : value }}</span>
    <span v-if="subtext" class="stat-note">{{ subtext }}</span>
  </div>
</template>

<script setup>
// One figure in a .stats-row strip: what it is, the number, and a line about
// it. Only `warning` and `error` colour the number; the rest stay plain.
defineProps({
  label: { type: String, required: true },
  value: { type: [String, Number], default: '–' },
  subtext: { type: String, default: '' },
  variant: { type: String, default: 'default' }, // default, success, warning, error, info
  isLoading: { type: Boolean, default: false },
})
</script>

<style scoped>
.stat-card { justify-content: flex-start; padding: 16px 20px; }
.stat-value { font-size: 28px; line-height: 36px; }
.warning .stat-value { color: var(--status-warn); }
.error .stat-value { color: var(--status-bad); }
@media (max-width: 560px) {
  .stat-card { padding: 12px 14px; }
  .stat-value { font-size: 24px; line-height: 30px; }
}
</style>
