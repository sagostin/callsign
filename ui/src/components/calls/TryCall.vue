<template>
  <section class="try">
    <h3>Try a call</h3>
    <p class="ch-hint">See what a call would do. Nothing rings.</p>
    <form class="form" @submit.prevent="run">
      <label>From<input v-model="f.caller" class="input-field ch-input" :placeholder="`Extension or ${locale.example}`"></label>
      <label>Caller's name<input v-model="f.name" class="input-field ch-input"></label>
      <label>They called
        <select v-model="f.called" class="input-field ch-input">
          <option value="">{{ mine ? 'Your' : "This extension's" }} extension</option>
          <option v-for="n in numbers" :key="n" :value="n">{{ n }}</option>
        </select>
      </label>
      <label>When<input v-model="f.at" type="datetime-local" class="input-field ch-input" title="Now, if empty"></label>
      <label>{{ mine ? 'Your phones' : 'The phones here' }}
        <select v-model="f.goes" class="input-field ch-input">
          <option value="answered">are answered</option>
          <option value="no_answer">aren't answered</option>
          <option value="on_phone">are on a call</option>
          <option value="offline">aren't signed in</option>
          <option value="dnd">are on do not disturb</option>
        </select>
      </label>
      <button class="ch-btn primary" :disabled="busy">Try it</button>
    </form>
    <p v-if="error" class="ch-error" role="alert">{{ error }}</p>

    <div v-if="result" class="result" aria-live="polite">
      <p class="ch-hint">At {{ when }}. Numbers rung elsewhere are taken as not answered, so every step shows.</p>
      <template v-for="st in result.stages" :key="st.when">
        <h4>{{ titleOf(st.when) }}</h4>
        <ul>
          <li v-for="(row, i) in st.rows" :key="i" :class="{ runs: row.runs }">
            <component :is="row.runs ? Check : X" class="mark" :aria-label="row.runs ? 'Runs' : 'Passed over'" />
            <div>
              <strong>{{ rowTitle(row) }}</strong><span v-if="!row.runs" class="why"> — {{ row.why }}</span>
              <ol v-if="row.tried.length">
                <li v-for="(s, k) in row.tried" :key="k" :class="{ cannot: !s.did }">{{ stepText(s) }}<span v-if="!s.did"> — can't: {{ s.why }}</span></li>
              </ol>
            </div>
          </li>
        </ul>
        <p v-if="!st.rows.some((x) => x.runs)" class="ch-hint">Nothing takes the call, so it ends.</p>
      </template>
    </div>
  </section>
</template>

<script setup>
import { onMounted, reactive, ref, computed, watch } from 'vue'
import { Check, X } from 'lucide-vue-next'
import { EVENTS, useCallHandlingText } from '@/services/callHandling'
import './calls.css'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const props = defineProps({
  api: { type: Object, required: true }, // extensionsAPI or portalCallHandlingAPI
  ownerId: { type: [Number, String], required: true },
  mine: { type: Boolean, default: false },
  rowTitle: { type: Function, required: true },
  list: { type: Object, default: null }, // the list shown: a result for an older one is cleared
})
const { stepText } = useCallHandlingText()
const f = reactive({ caller: '', name: '', called: '', at: '', goes: 'no_answer' })
const numbers = ref([])
onMounted(() => props.api.getCallChoices().then((r) => { numbers.value = r.data.numbers }).catch(() => {}))

const titleOf = (key) => EVENTS.find((e) => e.key === key)?.title || key
const result = ref(null)
const error = ref('')
const busy = ref(false)
const when = computed(() => `${new Date(result.value.at).toLocaleString([], { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })} (${result.value.zone})`)
watch(() => props.list, () => { result.value = null })

async function run() {
  busy.value = true
  error.value = ''
  try {
    result.value = (await props.api.tryCallHandling(props.ownerId, { ...f })).data
  } catch (e) {
    result.value = null
    error.value = e.data?.error || e.message || "Couldn't try the call"
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.try h3 { margin: 0 0 4px; font-size: 14px; }
.form { display: grid; grid-template-columns: repeat(auto-fill, minmax(190px, 1fr)); gap: 12px; align-items: end; margin-top: 14px; }
.form label { display: flex; flex-direction: column; gap: 5px; font-size: 12px; font-weight: 600; }
.form .ch-btn { justify-self: start; }
.result { margin-top: 18px; padding-top: 14px; border-top: 1px solid var(--border-color); font-size: 14px; }
.result h4 { margin: 14px 0 6px; font-size: 13px; color: var(--text-muted); font-weight: 600; }
.result ul { margin: 0; padding: 0; list-style: none; }
.result ul > li { display: flex; gap: 8px; padding: 5px 0; color: var(--text-muted); }
.result ul > li.runs { color: var(--text-primary); }
.mark { flex: 0 0 16px; width: 16px; height: 16px; margin-top: 3px; }
.runs .mark { color: #15803d; }
.result ol { margin: 4px 0 0; padding-left: 18px; }
.cannot { color: #b45309; }
</style>
