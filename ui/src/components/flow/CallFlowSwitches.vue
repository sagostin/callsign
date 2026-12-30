<template>
  <div class="switches">
    <p v-if="error" class="error" role="alert">{{ error }} <button type="button" class="link" @click="load">Try again</button></p>
    <p v-else-if="loading && !flows.length" class="none" role="status">Loading…</p>
    <div v-else-if="!flows.length" class="none">
      <p>No call flows to switch yet.</p>
      <p class="muted">A call flow sends calls to one place or another, such as by day and by night. Switch it here or by dialing its code.</p>
    </div>
    <div v-else class="cards">
      <article v-for="f in flows" :key="f.id" class="card" :aria-label="f.name">
        <header>
          <div>
            <h3>{{ f.name }}</h3>
            <p class="muted">Extension {{ f.extension }}{{ f.feature_code ? `, code ${f.feature_code}` : '' }}{{ f.enabled === false ? ' (turned off)' : '' }}</p>
          </div>
          <button v-if="f.destinations.length > 1" type="button" class="btn-secondary" :disabled="busy === f.id" @click="flip(f)">Switch to {{ stateName(f, next(f)) }}</button>
        </header>
        <p v-if="f.description" class="desc">{{ f.description }}</p>
        <ol>
          <li v-for="(d, i) in f.destinations" :key="i" :class="{ now: i === f.current_state }">
            <span class="name">{{ stateName(f, i) }}<span v-if="i === f.current_state" class="tag">Now</span></span>
            <span class="muted">{{ describeDestination(d.dest_type, d.dest_value) || 'Goes nowhere' }}{{ d.sound ? ', after a message' : '' }}</span>
          </li>
        </ol>
        <footer>
          <span class="muted">Changed {{ new Date(f.updated_at).toLocaleDateString() }}</span>
          <router-link class="link" :to="`/admin/call-flows/${f.id}`" :aria-label="`Edit ${f.name}`">Edit</router-link>
          <button type="button" class="link bad" :aria-label="`Delete ${f.name}`" @click="remove(f)">Delete</button>
        </footer>
      </article>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
// The tenant's call flows: which state each is in, and the switch.
import { inject, onMounted, ref } from 'vue'
import { callFlowsAPI } from '@/services/api'
import { useDestinations } from '@/services/destinations'

const emit = defineEmits(['changed'])
const toast = inject('toast', null)
const { describeDestination, usedByText, refresh: refreshDestinations } = useDestinations()

const flows = ref([])
const loading = ref(false)
const error = ref('')
const busy = ref(0)

const stateName = (f, i) => f.destinations[i]?.label || `state ${i + 1}`
const next = (f) => (f.current_state + 1) % f.destinations.length
const why = (e) => e.response?.data?.error || e.message

async function load() {
  loading.value = true
  error.value = ''
  try {
    const { data } = await callFlowsAPI.list()
    flows.value = (data || []).map((f) => ({ ...f, destinations: f.destinations || [], current_state: f.current_state || 0 }))
  } catch (e) {
    error.value = `Couldn't load the call flows: ${why(e)}`
  } finally {
    loading.value = false
  }
}
onMounted(load)
defineExpose({ load })

async function flip(f) {
  busy.value = f.id
  try {
    const res = await callFlowsAPI.toggle(f.id)
    // Someone may have switched it by phone since the list was loaded.
    toast?.success(`${f.name}: ${stateName(f, res.data?.current_state ?? next(f))}`)
    await load()
    emit('changed')
  } catch (e) {
    toast?.error(why(e), `Couldn't switch ${f.name}`)
  } finally {
    busy.value = 0
  }
}

async function remove(f) {
  const usage = await usedByText('call_flow', f.extension || f.id)
  if (!(await askFirst(`Delete "${f.name}"?${usage ? `\n\n${usage}` : ''}`, 'Delete'))) return
  try {
    await callFlowsAPI.delete(f.id)
    toast?.success(`${f.name} deleted`)
    await load()
    refreshDestinations()
    emit('changed')
  } catch (e) {
    toast?.error(why(e), `Couldn't delete ${f.name}`)
  }
}
</script>

<style scoped>
.switches { flex: 1; overflow: auto; padding: 20px; background: var(--bg-app); }
.cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr)); gap: 16px; align-items: start; }
.card { display: flex; flex-direction: column; gap: 12px; padding: 16px; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); font-size: 13px; }
header { display: flex; justify-content: space-between; align-items: flex-start; flex-wrap: wrap; gap: 8px 12px; }
h3 { margin: 0; font-size: 15px; overflow-wrap: anywhere; }
p { margin: 0; }
.desc { color: var(--text-secondary); overflow-wrap: anywhere; }
.muted { font-size: 12px; color: var(--text-muted); overflow-wrap: anywhere; }
ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
li { display: grid; gap: 2px; padding: 8px 10px; border: 1px solid transparent; border-radius: var(--radius-sm); background: var(--bg-app); }
li.now { border-color: var(--primary-color); background: var(--primary-light); }
.name { font-weight: 500; color: var(--text-primary); }
.tag { margin-left: 8px; font-size: 12px; font-weight: 500; color: var(--primary-text); }
footer { display: flex; align-items: center; gap: 14px; padding-top: 12px; border-top: 1px solid var(--border-color); }
footer .muted { margin-right: auto; }
.link { padding: 0; border: none; background: none; font-size: 13px; font-weight: 500; color: var(--primary-color); text-decoration: none; cursor: pointer; }
.link:hover { text-decoration: underline; }
.link.bad { color: var(--status-bad); }
.btn-secondary { min-height: 34px; padding: 6px 14px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: var(--bg-card); font-size: 13px; font-weight: 500; cursor: pointer; }
button:focus-visible, a:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 1px; }
.error { color: var(--status-bad); }
.none { display: grid; gap: 6px; padding: 48px 16px; text-align: center; }
.none .muted { justify-self: center; max-width: 52ch; }
</style>
