<template>
  <FormSection title="Usage and limits" description="What this tenant uses against its plan. Creating more than the plan allows is refused. Your provider sets the plan.">
    <p v-if="state === 'loading'" role="status" class="ul-note">Loading…</p>
    <p v-else-if="state" role="alert" class="ul-note">Usage couldn't be loaded: {{ state }}</p>
    <dl v-else class="ul">
      <div v-for="u in usage" :key="u.resource" class="ul-item">
        <dt>{{ u.label.charAt(0).toUpperCase() + u.label.slice(1) }}</dt>
        <dd>{{ amount(u) }}</dd>
        <div v-if="u.limit >= 0" class="ul-bar" aria-hidden="true"><div :class="level(u)" :style="{ width: share(u) + '%' }"></div></div>
      </div>
    </dl>
    <p class="ul-note">Mailbox size and how long recordings and faxes are kept are in
      <router-link :to="{ query: { section: 'defaults' } }">Call and voicemail defaults</router-link>.</p>
  </FormSection>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import FormSection from '@/components/forms/FormSection.vue'
import { tenantSettingsAPI } from '@/services/api'

const usage = ref([])
const state = ref('loading')
const amount = (u) => (u.limit < 0 ? `${u.text || u.used}, no limit` : u.text || `${u.used} of ${u.limit}`)
const share = (u) => (u.limit === 0 ? 100 : Math.min(100, Math.round((u.used / u.limit) * 100)))
const level = (u) => (share(u) >= 100 ? 'full' : share(u) >= 80 ? 'near' : 'fine')

onMounted(async () => {
  try {
    const d = (await tenantSettingsAPI.usage()).data
    usage.value = Array.isArray(d) ? d : []
    state.value = ''
  } catch (e) {
    state.value = e.message || 'the server didn’t answer'
  }
})
</script>

<style scoped>
.ul { margin: 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: var(--spacing-4) var(--spacing-6); }
.ul-item { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 6px; font-size: var(--text-sm); }
.ul-item dt { color: var(--text-muted); }
.ul-item dd { margin: 0; font-weight: var(--font-semibold); color: var(--text-primary); }
.ul-bar { flex-basis: 100%; height: 6px; border-radius: 3px; background: var(--border-color); overflow: hidden; }
.ul-bar > div { height: 100%; }
.ul-bar .fine { background: var(--status-good); }
.ul-bar .near { background: var(--status-warn); }
.ul-bar .full { background: var(--status-bad); }
.ul-note { margin: 0; font-size: var(--text-sm); color: var(--text-muted); }
</style>
