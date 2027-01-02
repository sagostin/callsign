<!-- Offers call notifications on the dialer, until answered or put away. -->
<script setup>
import { computed, ref } from 'vue'
import { app, allowNotifications } from '@/services/appInstall'
import { useModules } from '@/services/modules'

const KEY = 'callsign_app_prompt_hidden'
const { isModuleEnabled } = useModules()
const hidden = ref(localStorage.getItem(KEY) === '1')
const shown = computed(() => !hidden.value && app.secure && app.notifications === 'default' && isModuleEnabled('softphone'))
const hide = () => {
  hidden.value = true
  localStorage.setItem(KEY, '1')
}
</script>

<template>
  <div v-if="shown" class="app-prompt">
    <span>Get a notification when a call comes in, even while the app is closed.</span>
    <div>
      <button type="button" class="btn-secondary" @click="hide">Not now</button>
      <button type="button" class="btn-primary" @click="allowNotifications">Turn on</button>
    </div>
  </div>
</template>

<style scoped>
.app-prompt {
  display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap;
  width: 100%; max-width: 900px; margin: 0 auto 16px; padding: 12px 16px; font-size: 13px;
  background: var(--bg-card); border: 1px solid var(--border-color); border-radius: 8px;
}
.app-prompt div { display: flex; gap: 8px; }
</style>
