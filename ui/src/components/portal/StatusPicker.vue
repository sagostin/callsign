<template>
  <!-- One's own status: a button with it, and the panel to change it. -->
  <div v-if="myStatus.ready" class="picker" @click.stop @keydown.esc="open = false">
    <button type="button" class="pill" :aria-expanded="open" :aria-label="`Your status: ${label}`" @click="open = !open">
      <span class="dot" :class="myStatus.state" aria-hidden="true"></span>
      <span class="pill-text">{{ label }}</span>
      <ChevronDown class="chevron" />
    </button>

    <div v-if="open" class="panel" role="group" aria-label="Your status">
      <button v-for="s in STATES" :key="s.value" type="button" class="state" :aria-pressed="myStatus.state === s.value" :disabled="busy" @click="pick(s.value)">
        <span class="dot" :class="s.value" aria-hidden="true"></span>
        <span class="state-text">{{ s.label }}<small v-if="s.hint">{{ s.hint }}</small></span>
        <Check v-if="myStatus.state === s.value" class="check" />
      </button>

      <form class="note" @submit.prevent="saveNote">
        <label for="status-note">Note</label>
        <input id="status-note" v-model="note" maxlength="60" autocomplete="off" placeholder="In surgery, back at 3…">
        <label for="status-ends">Until</label>
        <div class="ends">
          <select id="status-ends" v-model="after">
            <option v-if="myStatus.until" value="keep">{{ untilText }}</option>
            <option value="">I change it</option>
            <option value="30m">In 30 minutes</option>
            <option value="1h">In 1 hour</option>
            <option value="4h">In 4 hours</option>
            <option value="today">The end of today</option>
          </select>
          <button type="submit" class="set" :disabled="busy || !changed">Set</button>
        </div>
        <p class="hint">Colleagues see your status and note next to your name.</p>
      </form>

      <div v-if="canKeep" class="keep"><button type="button" class="link" :disabled="busy" @click="keep">Save “{{ myStatus.note }}” to use again</button></div>

      <template v-if="myStatus.saved.length">
        <h4>Your statuses</h4>
        <ul class="chips">
          <li v-for="s in myStatus.saved" :key="s.state + s.note" class="chip">
            <button type="button" class="chip-pick" :disabled="busy" :aria-label="`${stateLabel(s.state)}: ${s.note}`" @click="pick(s.state, s.note)"><span class="dot" :class="s.state" aria-hidden="true"></span>{{ s.note }}</button>
            <button type="button" class="chip-drop" :disabled="busy" :aria-label="`Remove ${s.note}`" @click="drop(s)"><X /></button>
          </li>
        </ul>
      </template>
      <template v-if="ideas.length">
        <h4>Suggestions</h4>
        <ul class="chips">
          <li v-for="s in ideas" :key="s.note" class="chip">
            <button type="button" class="chip-pick" :disabled="busy" :aria-label="`${stateLabel(s.state)}: ${s.note}`" @click="pick(s.state, s.note)"><span class="dot" :class="s.state" aria-hidden="true"></span>{{ s.note }}</button>
          </li>
        </ul>
      </template>
    </div>
  </div>
</template>

<script setup>
import { computed, inject, ref, watch } from 'vue'
import { Check, ChevronDown, X } from 'lucide-vue-next'
import { STATES, stateLabel, myStatus, setMyStatus, saveMyStatuses, watchMyStatus } from '@/services/myStatus'

const open = defineModel('open', { type: Boolean, default: false })
const toast = inject('toast')
watchMyStatus()

const SUGGESTIONS = [
  { state: 'busy', note: 'In a meeting' }, { state: 'away', note: 'Lunch' },
  { state: 'away', note: 'Be right back' }, { state: 'available', note: 'Working remotely' },
]
const ideas = computed(() => SUGGESTIONS.filter((s) => !has(s)))
const has = (x) => myStatus.saved.some((s) => s.state === x.state && s.note === x.note)

const label = computed(() => (myStatus.note ? `${stateLabel(myStatus.state)} · ${myStatus.note}` : stateLabel(myStatus.state)))
const untilText = computed(() => {
  const t = new Date(myStatus.until)
  const today = t.toDateString() === new Date().toDateString()
  return t.toLocaleString([], { ...(today ? {} : { weekday: 'short' }), hour: 'numeric', minute: '2-digit' })
})

const note = ref('')
const after = ref('')
const reset = () => {
  note.value = myStatus.note
  after.value = myStatus.until ? 'keep' : ''
}
watch(open, (is) => { if (is) reset() })
// A status that ended, or was set elsewhere, while the panel is open.
watch(() => [myStatus.state, myStatus.note, myStatus.until], reset)
const changed = computed(() => note.value.trim() !== myStatus.note || after.value !== (myStatus.until ? 'keep' : ''))

const busy = ref(false)
async function run(fn, sorry) {
  busy.value = true
  try {
    await fn()
    return true
  } catch (err) {
    toast?.error(err.message || sorry)
    return false
  } finally {
    busy.value = false
  }
}

// Another status starts without the last one's note. The panel stays open
// after a plain one, so a note can be added.
async function pick(state, text = '') {
  if (!text && state === myStatus.state) return
  if (await run(() => setMyStatus(state, text), "Couldn't set your status") && text) open.value = false
}
async function saveNote() {
  if (changed.value && await run(() => setMyStatus(myStatus.state, note.value, after.value), "Couldn't set your status")) reset()
}

const canKeep = computed(() => myStatus.note && note.value.trim() === myStatus.note && !has(myStatus) && !SUGGESTIONS.some((s) => s.state === myStatus.state && s.note === myStatus.note))
const keep = () => run(() => saveMyStatuses([...myStatus.saved, { state: myStatus.state, note: myStatus.note }]), "Couldn't save it")
const drop = (s) => run(() => saveMyStatuses(myStatus.saved.filter((x) => x !== s)), "Couldn't remove it")
</script>

<style scoped>
.picker { position: relative; min-width: 0; }
.pill { display: flex; align-items: center; gap: 8px; max-width: 100%; padding: 8px 14px; border-radius: 99px; background: white; border: 1px solid var(--border-color); font: inherit; font-size: 13px; font-weight: 500; cursor: pointer; }
.pill:hover { background: var(--bg-app); border-color: var(--primary-color); }
.pill-text { max-width: 260px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.chevron { width: 14px; height: 14px; flex-shrink: 0; color: var(--text-muted); }
.dot { width: 8px; height: 8px; border-radius: 50%; flex-shrink: 0; background: #22c55e; }
.dot.away { background: #f59e0b; }
.dot.busy { background: #f97316; }
.dot.dnd { background: #ef4444; }
.panel { position: absolute; top: calc(100% + 8px); left: 0; width: 300px; max-width: calc(100vw - 100px); max-height: calc(100vh - 90px); overflow-y: auto; padding: 6px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); box-shadow: var(--shadow-md); z-index: 100; }
.state { display: flex; align-items: center; gap: 10px; width: 100%; padding: 8px 10px; background: none; border: none; border-radius: var(--radius-sm); font: inherit; font-size: 13px; color: var(--text-main); text-align: left; cursor: pointer; }
.state:hover { background: var(--bg-app); }
.state[aria-pressed="true"] { background: var(--primary-light); }
.state-text { flex: 1; }
.state-text small { display: block; font-size: 11px; color: var(--text-muted); }
.check { width: 14px; height: 14px; color: var(--primary-color); }
.note { display: grid; gap: 4px; margin-top: 6px; padding: 10px; border-top: 1px solid var(--border-color); }
.note label { font-size: 12px; font-weight: 600; color: var(--text-muted); }
.note input, .note select { width: 100%; min-width: 0; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: white; font: inherit; font-size: 13px; }
.note input { margin-bottom: 6px; }
.ends { display: flex; gap: 8px; }
.set { padding: 8px 16px; background: var(--primary-color); color: white; border: none; border-radius: var(--radius-sm); font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; }
.set:disabled { opacity: 0.5; cursor: default; }
.hint { margin: 4px 0 0; font-size: 12px; color: var(--text-muted); }
.keep { padding: 0 10px 8px; }
.link { padding: 0; background: none; border: none; font: inherit; font-size: 13px; font-weight: 500; color: var(--primary-color); text-align: left; overflow-wrap: anywhere; cursor: pointer; }
h4 { margin: 0; padding: 6px 10px; font-size: 12px; font-weight: 600; color: var(--text-muted); }
.chips { display: flex; flex-wrap: wrap; gap: 6px; margin: 0; padding: 0 10px 10px; list-style: none; }
.chip { display: flex; max-width: 100%; border: 1px solid var(--border-color); border-radius: 20px; background: var(--bg-app); }
.chip:hover { border-color: var(--primary-color); }
.chip button { display: flex; align-items: center; gap: 6px; min-width: 0; padding: 6px 10px; background: none; border: none; font: inherit; font-size: 12px; color: var(--text-main); text-align: left; overflow-wrap: anywhere; cursor: pointer; }
.chip .chip-drop { flex-shrink: 0; padding: 6px 8px 6px 0; color: var(--text-muted); }
.chip-drop svg { width: 12px; height: 12px; }
@media (max-width: 768px) {
  .pill-text { max-width: 130px; }
  .state { padding: 11px 10px; }
  .chip button { padding-block: 10px; }
}
</style>
