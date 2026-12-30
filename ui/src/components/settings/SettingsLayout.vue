<template>
  <div class="sl">
    <header class="form-page-head">
      <div class="form-page-heading">
        <router-link v-if="backTo" :to="backTo" class="form-page-back">← {{ backLabel }}</router-link>
        <h2 class="form-page-title">{{ title }}</h2>
        <p v-if="subtitle" class="form-page-subtitle">{{ subtitle }}</p>
      </div>
      <div v-if="$slots.actions" class="form-page-head-actions"><slot name="actions" /></div>
    </header>

    <div class="sl-body">
      <label class="sl-pick">
        <span class="ff-label">Section</span>
        <select :value="active" @change="pick">
          <optgroup v-for="g in groups" :key="g.title" :label="g.title">
            <option v-for="s in g.items" :key="s.id" :value="s.id">{{ s.label }}</option>
          </optgroup>
        </select>
      </label>

      <nav class="sl-nav" :aria-label="title">
        <div v-for="g in groups" :key="g.title" class="sl-group">
          <span class="sl-group-title">{{ g.title }}</span>
          <router-link v-for="s in g.items" :key="s.id" :to="to(s.id)" class="sl-link"
            :class="{ active: s.id === active }" :aria-current="s.id === active ? 'page' : undefined">
            <component :is="s.icon" class="sl-icon" aria-hidden="true" />
            <span>{{ s.label }}</span>
          </router-link>
        </div>
      </nav>

      <div class="sl-main"><slot :section="active" /></div>
    </div>
  </div>
</template>

<script setup>
// A settings page: a list of sections beside the open one, which the address
// names (?section=email-templates), so links and Back work. A section with
// fields to save is a SectionForm; the others save each change themselves.
//
//   <SettingsLayout title="Tenant Settings" :groups="[{ title, items: [{ id, label, icon }] }]" v-slot="{ section }">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'

const props = defineProps({
  title: { type: String, required: true },
  subtitle: { type: String, default: '' },
  backTo: { type: String, default: '' },
  backLabel: { type: String, default: 'Back' },
  groups: { type: Array, required: true },
})
const route = useRoute()
const router = useRouter()

// A section that doesn't exist (any more) opens the first one.
const active = computed(() => {
  const all = props.groups.flatMap((g) => g.items)
  return (all.find((s) => s.id === route.query.section) || all[0])?.id
})
const to = (id) => ({ query: { ...route.query, section: id } })
async function pick(e) {
  const list = e.target
  await router.push(to(list.value))
  list.value = active.value // they may have stayed, to save first
}
</script>

<style scoped>
.sl { display: flex; flex-direction: column; gap: var(--spacing-5); }
.sl-body { display: flex; align-items: flex-start; gap: var(--spacing-6); }
.sl-nav {
  width: 210px; flex-shrink: 0; position: sticky; top: 0;
  display: flex; flex-direction: column; gap: var(--spacing-4);
}
.sl-group { display: flex; flex-direction: column; gap: 2px; }
.sl-group-title { padding: 0 10px 4px; font-size: var(--text-xs); font-weight: var(--font-semibold); color: var(--text-muted); }
.sl-link {
  display: flex; align-items: center; gap: 10px; padding: 8px 10px;
  border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: var(--font-medium);
  color: var(--text-primary); text-decoration: none;
}
.sl-link:hover { background: var(--bg-hover); }
.sl-link.active { background: var(--primary-light); color: var(--primary-color); }
.sl-icon { width: 16px; height: 16px; flex-shrink: 0; }
.sl-main { flex: 1; min-width: 0; max-width: 820px; }
.sl-pick { display: none; }
.form-page-back { text-decoration: none; }

@media (max-width: 900px) {
  .sl-body { flex-direction: column; align-items: stretch; gap: var(--spacing-4); }
  .sl-nav { display: none; }
  .sl-main { max-width: none; }
  .sl-pick { display: flex; flex-direction: column; gap: 6px; }
  .sl-pick select {
    width: 100%; padding: 10px; font-size: 16px; color: var(--text-primary);
    background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  }
}
</style>
