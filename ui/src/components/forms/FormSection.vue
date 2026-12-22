<template>
  <section class="fs" :class="{ 'fs--flush': flush }">
    <header v-if="title || $slots.actions" class="fs-head">
      <div class="fs-head-text">
        <h3 v-if="title" class="fs-title">{{ title }}</h3>
        <p v-if="description" class="fs-desc">{{ description }}</p>
      </div>
      <div v-if="$slots.actions" class="fs-actions"><slot name="actions" /></div>
    </header>
    <div class="fs-body" :class="columns === 1 ? 'fs-cols-1' : 'fs-cols-2'">
      <slot />
    </div>
  </section>
</template>

<script setup>
// A titled group of fields. Children are laid out in a two-column grid (one
// column on narrow screens); give a FormField `full` to span the row, or set
// columns="1" for a single column.
defineProps({
  title: { type: String, default: '' },
  description: { type: String, default: '' },
  columns: { type: [Number, String], default: 2 },
  // No card chrome (for sections inside a modal).
  flush: { type: Boolean, default: false },
})
</script>
