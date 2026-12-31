<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Audio</h2>
      <p class="text-muted text-sm">{{ system
        ? "What you add here is for every tenant. Each tenant has the same page for its own, which only it uses."
        : "What you add here is yours alone. Items marked Shared come from your provider." }}</p>
    </div>
  </div>

  <div class="tabs">
    <router-link v-for="t in TABS" :key="t.id" class="tab" :class="{ active: tab === t.id }" :aria-current="tab === t.id ? 'page' : null" :to="{ query: { tab: t.id } }" replace>{{ t.label }}</router-link>
  </div>

  <component :is="TABS.find((t) => t.id === tab).is" :key="tab" :api="api" :system="system" v-bind="tab === 'recordings' ? { adding: !!$route.query.add } : {}" />
</template>

<script setup>
// Recordings, phrases, music on hold and system prompts. One page for a tenant's own
// and, with `system`, for what the system admin shares with everyone.
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import RecordingsTab from '@/components/audio/RecordingsTab.vue'
import PhrasesTab from '@/components/audio/PhrasesTab.vue'
import MusicTab from '@/components/audio/MusicTab.vue'
import PromptsTab from '@/components/audio/PromptsTab.vue'
import { audioAPI, sharedAudioAPI } from '@/services/api'

const props = defineProps({ system: { type: Boolean, default: false } })
const TABS = [
  { id: 'recordings', label: 'Recordings', is: RecordingsTab },
  { id: 'phrases', label: 'Phrases', is: PhrasesTab },
  { id: 'music', label: 'Music on hold', is: MusicTab },
  { id: 'prompts', label: 'System prompts', is: PromptsTab },
]
const route = useRoute()
const tab = computed(() => (TABS.some((t) => t.id === route.query.tab) ? route.query.tab : 'recordings'))
const api = props.system ? sharedAudioAPI : audioAPI
</script>

<style scoped>
.view-header { margin-bottom: var(--spacing-lg); }
.header-content p { max-width: 80ch; }
.tabs { display: flex; gap: 4px; margin-bottom: 20px; border-bottom: 1px solid var(--border-color); overflow-x: auto; }
.tab { padding: 10px 16px; font-size: var(--text-sm); font-weight: 500; color: var(--text-muted); border-bottom: 2px solid transparent; text-decoration: none; white-space: nowrap; }
.tab:hover { color: var(--text-primary); }
.tab.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
@media (max-width: 480px) { .tab { padding: 10px; } }
</style>
