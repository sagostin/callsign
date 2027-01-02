<template>
  <section class="cq" aria-labelledby="ur-title">
    <div class="cq-head">
      <div>
        <h3 id="ur-title">By extension and number</h3>
        <p v-if="by === 'extension'" class="cq-desc">
          Calls each extension made and took. A call to a ring group or queue counts for whoever answered it; missed
          are calls to the extension that nobody picked up.
        </p>
        <p v-else class="cq-desc">
          Calls that came in to each phone number. Answered includes menus and voicemail; put through means someone
          picked up.
        </p>
      </div>
      <div class="cq-controls">
        <label class="cq-field">
          <span>Show</span>
          <select v-model="by" class="input-field">
            <option value="extension">Extensions</option>
            <option value="number">Phone numbers</option>
          </select>
        </label>
        <button class="btn-secondary" type="button" @click="exportCsv">Export CSV</button>
      </div>
    </div>

    <p v-if="error" class="cq-error" role="alert">{{ error }}</p>
    <p v-else-if="loaded && !rows.length" class="cq-empty">
      {{ by === 'extension' ? 'There are no extensions yet.' : 'There are no phone numbers yet.' }}
    </p>

    <template v-else-if="loaded">
      <div class="cq-table-wrap">
        <table v-stack v-if="shownBy === 'extension'" class="cq-table">
          <thead>
            <tr>
              <th>Extension</th>
              <th class="num">Made, outside</th>
              <th class="num">Made, inside</th>
              <th class="num">Answered</th>
              <th class="num">Missed</th>
              <th class="num">Talk time</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in shown" :key="r.extension">
              <td>
                <router-link :to="records({ extension: r.extension })" title="See the calls">{{ r.name }}</router-link>
                <span v-if="r.deleted" class="ur-note"> (deleted)</span>
              </td>
              <td class="num">{{ r.made_outside.toLocaleString() }}</td>
              <td class="num">{{ r.made_inside.toLocaleString() }}</td>
              <td class="num">{{ r.answered.toLocaleString() }}</td>
              <td class="num">{{ r.missed.toLocaleString() }}</td>
              <td class="num">{{ time(r.talk_sec) }}</td>
            </tr>
          </tbody>
        </table>
        <table v-stack v-else class="cq-table">
          <thead>
            <tr>
              <th>Number</th>
              <th class="num">Calls</th>
              <th class="num">Answered</th>
              <th class="num">Put through</th>
              <th class="num">Talk time</th>
              <th>Last call</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in shown" :key="r.number">
              <td>
                <router-link :to="records({ number: r.number })" title="See the calls">{{ formatPhoneNumber(r.number) }}</router-link>
                <span v-if="r.description" class="ur-note"> {{ r.description }}</span>
                <span v-if="!r.own" class="ur-note"> (no longer yours)</span>
              </td>
              <td class="num">{{ r.calls.toLocaleString() }}</td>
              <td class="num">{{ r.answered.toLocaleString() }}</td>
              <td class="num">{{ r.spoke.toLocaleString() }}</td>
              <td class="num">{{ time(r.talk_sec) }}</td>
              <td class="ur-when">{{ r.last_call ? when(r.last_call) : 'None in this period' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <button v-if="rows.length > few" class="btn-secondary ur-more" type="button" :aria-expanded="all" @click="all = !all">
        {{ all ? 'Show fewer' : `Show all ${rows.length}` }}
      </button>
    </template>
  </section>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { reportsAPI } from '@/services/api'
import { formatPhoneNumber } from '@/utils/formatters'

const props = defineProps({ start: { type: String, default: '' }, end: { type: String, default: '' } })
const route = useRoute()

const few = 10
const by = ref('extension')
const shownBy = ref('extension') // what rows holds, while the other loads
const all = ref(false)
const loaded = ref(false)
const error = ref('')
const zone = ref('')
const rows = ref([])
const shown = computed(() => (all.value ? rows.value : rows.value.slice(0, few)))

let asked = 0
async function load() {
  if (!props.start || !props.end) return
  const mine = ++asked
  const what = by.value
  try {
    const get = what === 'extension' ? reportsAPI.extensionUsage : reportsAPI.numberUsage
    const res = await get({ start: props.start, end: props.end })
    if (mine !== asked) return
    error.value = ''
    zone.value = res._meta.time_zone
    rows.value = res.data
    shownBy.value = what
    loaded.value = true
  } catch (e) {
    if (mine === asked) error.value = e.message || "Couldn't load the report"
  }
}
watch(() => [props.start, props.end, by.value], load, { immediate: true })
watch(by, () => { all.value = false })

// The call records behind a row, for the same days.
const records = (query) => ({
  path: route.path.replace(/\/reports\/?$/, '/cdr'),
  query: { ...query, start: props.start, end: props.end },
})

function time(sec) {
  if (sec < 60) return `${sec} s`
  const m = Math.round(sec / 60)
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${m % 60} min`
}
const when = (at) => new Date(at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short', timeZone: zone.value })

async function exportCsv() {
  const type = `${by.value}s`
  try {
    const res = await reportsAPI.export({ type, start: props.start, end: props.end })
    const url = URL.createObjectURL(new Blob([res.data], { type: 'text/csv' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `${type}-${props.start}-to-${props.end}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch (e) {
    error.value = e.message || "Couldn't export"
  }
}
</script>

<style scoped src="./report.css"></style>
<style scoped>
.ur-note { color: var(--text-muted, #64748b); }
.ur-when { white-space: nowrap; }
.ur-more { margin-top: 10px; }
</style>
