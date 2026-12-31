<template>
  <FormSection title="Server" :columns="1" :description="`Its phones, calls and files are on one server.`">
    <p v-if="error" class="tm-bad" role="alert">{{ error }}</p>
    <p v-if="!home" role="status">Loading…</p>
    <template v-else>
      <p class="tm-line">It lives on <strong>{{ home }}</strong><template v-if="!homeRuns">, which <span class="tm-bad">isn't running</span></template>.<template v-if="copy">{{ ' ' }}{{ copy.server }} has copies of its files, from {{ when(copy.copied_at) }}.</template></p>

      <div v-if="open" class="tm-now" role="status">
        <p class="tm-line"><strong>{{ stage.title }}</strong></p>
        <p class="tm-line">{{ stage.text }}</p>
        <p v-if="move.problem" class="tm-line tm-bad">{{ move.problem }}</p>
        <button v-if="move.status !== 'finishing'" type="button" class="btn btn-secondary" :disabled="busy" @click="cancel">Cancel the move</button>
      </div>
      <p v-else-if="move?.status === 'failed'" class="tm-line tm-bad" role="alert">The move to {{ move.to }} failed, so it stays here: {{ move.problem }}.</p>
      <p v-else-if="move?.status === 'done' && move.to === home" class="tm-line text-muted">
        Moved here from {{ move.from }} on {{ when(move.switched_at) }}.
        <span v-if="move.problem" class="tm-bad">{{ move.problem }}.</span>
      </p>

      <form v-if="!open && others.length" class="cs-form tm-form" @submit.prevent="start">
        <FormField label="Move it to" for="tm-to">
          <select id="tm-to" v-model="to" class="input-field">
            <option value="" disabled>Choose a server</option>
            <option v-for="s in others" :key="s.name" :value="s.name">{{ s.name }} ({{ count(s.tenants, 'tenant') }})</option>
          </select>
        </FormField>
        <template v-if="to">
          <fieldset v-if="homeRuns" class="tm-when">
            <legend class="form-label">When</legend>
            <label class="tm-pick"><input v-model="whenIdle" type="radio" :value="true" /><span>As soon as nobody is on a call</span></label>
            <label class="tm-pick"><input v-model="whenIdle" type="radio" :value="false" /><span>Once its files are copied. Calls then in progress are cut off<template v-if="has?.calls != null"> ({{ count(has.calls, 'call') }} now)</template></span></label>
          </fieldset>
          <ul class="tm-know">
            <li v-if="homeRuns">Its files are copied first{{ has ? ` (${count(has.files, 'file')}, ${size(has.file_bytes)})` : '' }}. It keeps working meanwhile.</li>
            <li v-else-if="copy">It works on {{ to }} at once{{ to === copy.server ? ', with its files' : `, and gets its files from ${copy.server}` }} as they were {{ when(copy.copied_at) }}. What came in later follows when {{ home }} is back.</li>
            <li v-else>It works on {{ to }} at once, but without the files that are only on {{ home }}: voicemail, recordings, greetings and music. They follow when {{ home }} is back.</li>
            <li>Point <strong>{{ tenant.domain }}</strong> at {{ to }} in DNS as soon as it has moved. Until then its phones can't sign in. Shorten the record's TTL beforehand, so that they notice quickly.</li>
            <li>Have your carriers send its numbers' calls to {{ to }}.</li>
            <li v-if="has?.trunks?.length">Trunks that sign in from {{ home }} can't be used there: {{ has.trunks.join(', ') }}. If it calls out through one, give it another trunk first.</li>
          </ul>
          <div><button type="submit" class="btn btn-primary" :disabled="busy">{{ busy ? 'Starting…' : 'Move it' }}</button></div>
        </template>
      </form>
      <p v-else-if="!open" class="tm-line text-muted">No other server is running, so it can't be moved now.</p>
    </template>
  </FormSection>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { askFirst } from '@/composables/useAsk'
import { systemAPI } from '@/services/api'

const props = defineProps({ tenant: { type: Object, required: true } })
const servers = ref([])
const home = ref('')
const move = ref(null)
const copies = ref([]) // of its files, on other servers
const has = ref(null) // what it has on its server now
const to = ref('')
const whenIdle = ref(true)
const busy = ref(false)
const error = ref('')
let timer = null
let gone = false

const count = (n, what) => `${(n || 0).toLocaleString()} ${what}${n === 1 ? '' : 's'}`
const when = (v) => new Date(v).toLocaleString()
const size = (n) => (n >= 2 ** 30 ? `${(n / 2 ** 30).toFixed(1)} GB` : `${(n / 2 ** 20).toFixed(1)} MB`)
const running = computed(() => servers.value.filter((s) => s.address && s.state === 'working'))
const homeRuns = computed(() => running.value.some((s) => s.name === home.value))
const others = computed(() => running.value.filter((s) => s.name !== home.value))
const open = computed(() => ['copying', 'waiting', 'finishing'].includes(move.value?.status))
const copy = computed(() => copies.value.find((c) => c.copied_at && c.from === home.value && c.server !== home.value))
const stage = computed(() => {
  const m = move.value
  const files = m.files ? ` ${count(m.files, 'file')} so far.` : ''
  return {
    copying: { title: `Copying its files to ${m.to}`, text: `It still works on ${m.from}.${files}` },
    waiting: { title: `Waiting until nobody is on a call`, text: `It still works on ${m.from}. Its files are copied, and it moves to ${m.to} by itself.` },
    finishing: { title: `It works on ${m.to} now`, text: `Point ${props.tenant.domain} at ${m.to} in DNS. The last files from ${m.from} are still to come.` },
  }[m.status]
})

async function load() {
  clearTimeout(timer)
  try {
    const [t, m, s] = await Promise.all([systemAPI.getTenant(props.tenant.id), systemAPI.getTenantMove(props.tenant.id), systemAPI.listServers()])
    servers.value = s.data || []
    move.value = m.data
    copies.value = m._meta?.copies || []
    if (home.value !== t.data.server) {
      home.value = t.data.server
      to.value = ''
      has.value = null
    }
    error.value = ''
    if (!has.value && homeRuns.value && !open.value) {
      has.value = (await systemAPI.previewTenantMove(props.tenant.id).catch(() => null))?.data || null
    }
  } catch (e) {
    error.value = `Its server couldn't be looked up: ${e.message}`
  }
  if (!gone) timer = setTimeout(load, open.value ? 2000 : 15000)
}

async function start() {
  const lost = !homeRuns.value
  if (lost && !(await askFirst(`Move "${props.tenant.name}" to ${to.value}${copy.value ? '' : ' without its files'}? Do this only if ${home.value} is really down. If it still runs, but can't reach the database, phones there go on until it's stopped.`, 'Move it'))) return
  busy.value = true
  try {
    move.value = (await systemAPI.moveTenant(props.tenant.id, to.value, { when_idle: !lost && whenIdle.value, even_lost: lost })).data
    await load()
  } catch (e) {
    error.value = `It couldn't be moved: ${e.message}`
  } finally {
    busy.value = false
  }
}

async function cancel() {
  busy.value = true
  try {
    await systemAPI.cancelTenantMove(props.tenant.id)
    await load()
  } catch (e) {
    await load()
    error.value = `It couldn't be cancelled: ${e.message}`
  } finally {
    busy.value = false
  }
}

onMounted(load)
onUnmounted(() => { gone = true; clearTimeout(timer) })
</script>

<style scoped>
.tm-line { margin: 0; font-size: var(--text-sm); overflow-wrap: anywhere; }
.tm-bad { margin: 0; font-size: var(--text-sm); color: var(--status-bad); }
.tm-now { display: flex; flex-direction: column; align-items: flex-start; gap: var(--spacing-2); padding: 12px 14px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); }
.tm-form { display: flex; flex-direction: column; gap: var(--spacing-4); }
.tm-when { border: 0; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--spacing-2); }
.tm-pick { display: flex; align-items: baseline; gap: var(--spacing-2); font-size: var(--text-sm); }
.tm-know { margin: 0; padding-left: 1.2em; display: flex; flex-direction: column; gap: var(--spacing-2); font-size: var(--text-sm); overflow-wrap: anywhere; }
</style>
