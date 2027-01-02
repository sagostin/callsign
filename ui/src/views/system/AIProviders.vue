<template>
  <div class="aip">
    <div class="view-header">
      <div class="header-content">
        <h2>AI Providers</h2>
        <p class="text-muted text-sm">The services CallSign uses to transcribe calls and voicemail, read text aloud, and write summaries.</p>
      </div>
      <div v-if="tab !== 'templates' && tab !== 'usage'" class="header-actions">
        <button class="btn btn-primary" @click="panel?.openForm()">
          <PlusIcon class="btn-icon" aria-hidden="true" /> {{ { models: 'Add language model', voices: 'Add voice provider' }[tab] || 'Add speech provider' }}
        </button>
      </div>
    </div>

    <div class="tabs" role="tablist" aria-label="Kind of provider">
      <button id="aip-tab-speech" class="tab" role="tab" :aria-selected="tab === 'speech'" aria-controls="aip-panel"
        :class="{ active: tab === 'speech' }" @click="go('speech')">
        <AudioLinesIcon class="tab-icon" aria-hidden="true" /> Transcription
      </button>
      <button id="aip-tab-voices" class="tab" role="tab" :aria-selected="tab === 'voices'" aria-controls="aip-panel"
        :class="{ active: tab === 'voices' }" @click="go('voices')">
        <Volume2Icon class="tab-icon" aria-hidden="true" /> Voices
      </button>
      <button id="aip-tab-models" class="tab" role="tab" :aria-selected="tab === 'models'" aria-controls="aip-panel"
        :class="{ active: tab === 'models' }" @click="go('models')">
        <SparklesIcon class="tab-icon" aria-hidden="true" /> Language models
      </button>
      <button id="aip-tab-templates" class="tab" role="tab" :aria-selected="tab === 'templates'" aria-controls="aip-panel"
        :class="{ active: tab === 'templates' }" @click="go('templates')">
        <FileTextIcon class="tab-icon" aria-hidden="true" /> Summary templates
      </button>
      <button id="aip-tab-usage" class="tab" role="tab" :aria-selected="tab === 'usage'" aria-controls="aip-panel"
        :class="{ active: tab === 'usage' }" @click="go('usage')">
        <ChartIcon class="tab-icon" aria-hidden="true" /> Usage
      </button>
    </div>

    <section id="aip-panel" role="tabpanel" :aria-labelledby="'aip-tab-' + tab">
      <SpeechProviders v-if="tab === 'speech' || tab === 'voices'" :key="tab" ref="panel"
        :job="tab === 'voices' ? 'speak' : 'transcribe'" @changed="follow" />
      <LanguageModels v-else-if="tab === 'models'" ref="panel" />
      <AIUsage v-else-if="tab === 'usage'" />
      <div v-else class="aip-templates">
        <p class="text-muted text-sm">
          The defaults for every tenant's AI summaries, added to the built-in templates. A tenant that saves its own
          template uses that instead.
        </p>
        <SummaryTemplates scope="system" />
      </div>
    </section>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Plus as PlusIcon, AudioLines as AudioLinesIcon, Volume2 as Volume2Icon, Sparkles as SparklesIcon, FileText as FileTextIcon, ChartColumn as ChartIcon } from 'lucide-vue-next'
import SummaryTemplates from '@/components/settings/SummaryTemplates.vue'
import SpeechProviders from './SpeechProviders.vue'
import LanguageModels from './LanguageModels.vue'
import AIUsage from '@/components/system/AIUsage.vue'

const route = useRoute()
const router = useRouter()
const panel = ref(null)
const tab = computed(() => (['voices', 'models', 'templates', 'usage'].includes(route.query.tab) ? route.query.tab : 'speech'))
const go = (t) => router.replace({ query: t === 'speech' ? {} : { tab: t } })
// A provider whose job changed is on the other tab.
const follow = (p) => {
  if (tab.value === 'speech' && !p.transcribes) go('voices')
  else if (tab.value === 'voices' && !p.speaks) go('speech')
}
</script>

<style scoped>
.tab { display: inline-flex; align-items: center; gap: 6px; }
.tab-icon { width: 16px; height: 16px; flex-shrink: 0; }
.aip { display: flex; flex-direction: column; gap: var(--spacing-4); }
.aip .view-header { margin-bottom: 0; }
.aip .tabs { margin-bottom: 0; }
.aip-templates { display: flex; flex-direction: column; gap: var(--spacing-3); }
.aip-templates > p { margin: 0; max-width: 72ch; }
</style>
