<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Extension Profiles</h2>
        <p class="text-muted text-sm">What a group of extensions shares: call handling, ringing, recording, and what they may do.</p>
      </div>
      <button v-if="profiles.length" type="button" class="ch-btn primary" @click="startNew">New profile</button>
    </div>

    <p v-if="loadError" class="ch-error" role="alert">{{ loadError }}</p>
    <p v-else-if="loading" class="text-muted">Loading…</p>
    <div v-else-if="!profiles.length" class="empty">
      <h3>No profiles yet</h3>
      <p>Make one for each kind of extension, such as reception or the sales team, then choose it on those extensions.</p>
      <button type="button" class="ch-btn primary" @click="startNew">New profile</button>
    </div>

    <ul v-else class="grid">
      <li v-for="p in profiles" :key="p.id">
        <router-link :to="`/admin/extension-profiles/${p.id}`" class="top">
          <span class="mark" :style="{ background: p.color || '#6366f1' }" aria-hidden="true">{{ p.name.charAt(0) }}</span>
          <span class="names"><strong>{{ p.name }}</strong><span>{{ p.extension_count }} {{ p.extension_count === 1 ? 'extension' : 'extensions' }}</span></span>
        </router-link>
        <dl>
          <div v-for="[label, text] in profileSummary(p)" :key="label"><dt>{{ label }}</dt><dd>{{ text }}</dd></div>
        </dl>
        <div class="foot">
          <router-link class="ch-link" :to="`/admin/extension-profiles/${p.id}`">Edit</router-link>
          <button type="button" class="ch-link" :disabled="busy" @click="duplicate(p)">Duplicate</button>
          <button type="button" class="ch-link danger" :disabled="busy" @click="remove(p)">Delete</button>
        </div>
      </li>
    </ul>

    <CallDialog v-if="creating" small title="New profile" :error="error" :saving="busy" @close="creating = false" @save="create">
      <label class="name">Name
        <input v-model="name" class="ch-input" maxlength="80" placeholder="Sales team" @keydown.enter.prevent="create">
      </label>
      <p class="ch-hint">It starts by allowing forwarding outside and the portal, and leaves the rest to each extension. You choose what it sets on the next page.</p>
    </CallDialog>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { inject, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import CallDialog from '@/components/calls/CallDialog.vue'
import { extensionProfilesAPI } from '@/services/api'
import { PROFILE_COLOURS, profileSummary } from './extensionProfileText'
import '@/components/calls/calls.css'

const toast = inject('toast', null)
const router = useRouter()
const profiles = ref([])
const loading = ref(true)
const loadError = ref('')
const busy = ref(false)
const creating = ref(false)
const name = ref('')
const error = ref('')
const why = (e, or) => e.data?.error || e.message || or

async function load() {
  try {
    profiles.value = (await extensionProfilesAPI.list()).data || []
    loadError.value = ''
  } catch (e) {
    loadError.value = why(e, "Couldn't load the profiles")
  } finally {
    loading.value = false
  }
}
onMounted(load)

function startNew() {
  name.value = error.value = ''
  creating.value = true
}
async function create() {
  if (busy.value) return
  error.value = name.value.trim() ? '' : 'Give the profile a name'
  if (error.value) return
  busy.value = true
  try {
    const colours = Object.keys(PROFILE_COLOURS)
    const { data } = await extensionProfilesAPI.create({
      name: name.value, color: colours.find((c) => !profiles.value.some((p) => p.color === c)) || colours[0],
      permissions: { portal: true },
    })
    router.push(`/admin/extension-profiles/${data.id}`)
  } catch (e) {
    error.value = why(e, "Couldn't make the profile")
  } finally {
    busy.value = false
  }
}
async function act(what, done) {
  busy.value = true
  try {
    await what()
    toast?.success?.(done)
  } catch (e) {
    toast?.error?.(why(e, "Couldn't do that"))
  } finally {
    await load()
    busy.value = false
  }
}
const duplicate = (p) => act(() => extensionProfilesAPI.duplicate(p.id), 'Profile copied')
async function remove(p) {
  const n = p.extension_count
  const after = n ? ` ${n === 1 ? 'The extension using it keeps' : `The ${n} extensions using it keep`} the class of service, tags, portal, monitoring and recording it set. Its call handling, ring time, locks and limits on forwarding and star codes go.` : ''
  if (await askFirst(`Delete the profile "${p.name}"?${after}`, 'Delete')) act(() => extensionProfilesAPI.delete(p.id), 'Profile deleted')
}
</script>

<style scoped>
.view-header { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 12px; margin-bottom: 20px; }
.view-header h2 { margin: 0 0 4px; }
.empty { padding: 48px 20px; border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px); background: #fff; text-align: center; }
.empty h3 { margin: 0 0 8px; font-size: 16px; }
.empty p { max-width: 46ch; margin: 0 auto 16px; font-size: 14px; color: var(--text-muted); }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr)); gap: 16px; margin: 0; padding: 0; list-style: none; }
.grid li { display: flex; flex-direction: column; padding: 16px 18px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px); background: #fff; }
.top { display: flex; align-items: center; gap: 12px; color: inherit; text-decoration: none; }
.top:hover strong { text-decoration: underline; }
.mark { display: grid; place-items: center; flex: 0 0 auto; width: 36px; height: 36px; border-radius: 8px; color: #fff; font-weight: 700; }
.names { display: flex; flex-direction: column; min-width: 0; overflow-wrap: anywhere; }
.names span { font-size: 12px; color: var(--text-muted); }
dl { flex: 1; margin: 14px 0 8px; font-size: 13px; }
dl div { display: grid; grid-template-columns: 100px 1fr; gap: 8px; padding: 3px 0; }
dt { color: var(--text-muted); }
dd { margin: 0; }
.foot { display: flex; gap: 16px; }
.foot a { text-decoration: none; }
.danger { color: #b91c1c; }
.name { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; }
</style>
