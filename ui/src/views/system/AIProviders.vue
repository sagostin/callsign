<template>
  <div class="aip">
    <div class="view-header">
      <div class="header-content">
        <h2>AI providers</h2>
        <p class="text-muted text-sm">The services CallSign uses to transcribe and summarize calls and voicemail.</p>
      </div>
      <div class="header-actions">
        <button class="btn btn-primary" @click="panel?.openForm()">
          <PlusIcon class="btn-icon" aria-hidden="true" /> {{ tab === 'models' ? 'Add language model' : 'Add speech provider' }}
        </button>
      </div>
    </div>

    <div class="tabs" role="tablist" aria-label="Kind of provider">
      <button id="aip-tab-speech" class="tab" role="tab" :aria-selected="tab === 'speech'" aria-controls="aip-panel"
        :class="{ active: tab === 'speech' }" @click="go('speech')">
        <AudioLinesIcon class="tab-icon" aria-hidden="true" /> Transcription
      </button>
      <button id="aip-tab-models" class="tab" role="tab" :aria-selected="tab === 'models'" aria-controls="aip-panel"
        :class="{ active: tab === 'models' }" @click="go('models')">
        <SparklesIcon class="tab-icon" aria-hidden="true" /> Language models
      </button>
    </div>

    <section id="aip-panel" role="tabpanel" :aria-labelledby="'aip-tab-' + tab">
      <SpeechProviders v-if="tab === 'speech'" ref="panel" />
      <LanguageModels v-else ref="panel" />
    </section>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Plus as PlusIcon, AudioLines as AudioLinesIcon, Sparkles as SparklesIcon } from 'lucide-vue-next'
import SpeechProviders from './SpeechProviders.vue'
import LanguageModels from './LanguageModels.vue'

const route = useRoute()
const router = useRouter()
const panel = ref(null)
const tab = computed(() => (route.query.tab === 'models' ? 'models' : 'speech'))
const go = (t) => router.replace({ query: t === 'models' ? { tab: 'models' } : {} })
</script>

<style scoped>
.aip { display: flex; flex-direction: column; gap: var(--spacing-4); }
.aip .view-header { margin-bottom: 0; }
.aip .tabs { margin-bottom: 0; }
</style>
