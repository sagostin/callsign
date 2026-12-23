<template>
  <div class="tx cs-form">
    <div v-if="loadError" class="ff-error" role="alert">{{ loadError }}</div>

    <!-- USAGE -->
    <section v-if="usage" class="tx-section" aria-labelledby="tx-usage-title">
      <h4 id="tx-usage-title" class="tx-title">Texts sent</h4>
      <dl class="tx-usage">
        <div v-for="u in usageRows" :key="u.label" class="tx-usage-item">
          <dt>{{ u.label }}</dt>
          <dd>
            <strong>{{ u.used }}</strong>
            <span class="tx-of">{{ u.limit < 0 ? 'no limit' : `of ${u.limit}` }}</span>
          </dd>
        </div>
      </dl>
      <p class="tx-intro">Your plan sets the limits. Past one, sends are refused until the period ends; replies to STOP and HELP still go.</p>
    </section>

    <!-- AUTOMATIC REPLIES -->
    <section class="tx-section" aria-labelledby="tx-replies-title">
      <div>
        <h4 id="tx-replies-title" class="tx-title">STOP and HELP</h4>
        <p class="tx-intro">
          When someone texts STOP (or UNSUBSCRIBE, CANCEL, END, QUIT) to one of your numbers, texts from that number to them are blocked until they text START.
          This always happens. The replies below are optional; each goes to a person at most once an hour.
        </p>
      </div>
      <label class="form-check">
        <input v-model="form.auto_replies" type="checkbox" />
        Reply automatically
      </label>
      <fieldset class="tx-replies" :disabled="!form.auto_replies">
        <label v-for="r in REPLIES" :key="r.key" class="ff">
          <span class="ff-label">{{ r.label }}</span>
          <textarea v-model="form[r.key]" class="input-field" rows="2" maxlength="320" :placeholder="defaults[r.key]"></textarea>
          <span class="ff-hint">{{ r.hint }} {name} becomes your organization's name. Empty uses the wording shown.</span>
        </label>
      </fieldset>
      <p v-if="saveError" class="ff-error" role="alert">{{ saveError }}</p>
      <div class="tx-actions">
        <span v-if="saved" class="tx-saved" role="status">Saved</span>
        <button class="btn btn-primary btn-sm" type="button" :disabled="saving || !dirty" @click="save">{{ saving ? 'Saving…' : 'Save replies' }}</button>
      </div>
    </section>

    <!-- OPT-OUTS -->
    <section class="tx-section" aria-labelledby="tx-optout-title">
      <div>
        <h4 id="tx-optout-title" class="tx-title">People who opted out</h4>
        <p class="tx-intro">Remove someone only if they asked to get texts again some other way. Texting START does it for them.</p>
      </div>
      <p v-if="!optOuts.length" class="tx-empty">No one has opted out.</p>
      <table v-else class="tx-table">
        <thead><tr><th scope="col">Person</th><th scope="col">Your number</th><th scope="col">Texted</th><th scope="col">When</th><th scope="col"><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          <tr v-for="o in optOuts" :key="o.id">
            <td class="mono">{{ o.peer }}</td>
            <td class="mono">{{ o.number }}</td>
            <td>{{ o.keyword || 'STOP' }}</td>
            <td>{{ fmtDate(o.created_at) }}</td>
            <td>
              <div class="tx-row-actions">
                <button v-if="confirming !== o.id" class="btn btn-secondary btn-sm" type="button" @click="confirming = o.id">Remove</button>
                <template v-else>
                  <button class="btn btn-secondary btn-sm" type="button" @click="confirming = null">Keep</button>
                  <button class="btn btn-primary btn-sm" type="button" :aria-label="'Remove the opt-out for ' + o.peer" @click="removeOptOut(o)">Remove</button>
                </template>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { messagingNumbersAPI } from '@/services/api'

const REPLIES = [
  { key: 'stop_reply', label: 'Reply to STOP', hint: 'Confirms they won’t get more texts.' },
  { key: 'start_reply', label: 'Reply to START', hint: 'Confirms texts are back on.' },
  { key: 'help_reply', label: 'Reply to HELP', hint: 'Says who you are and how to stop.' },
]

const form = ref({ auto_replies: true, stop_reply: '', start_reply: '', help_reply: '' })
const original = ref('')
const defaults = ref({})
const usage = ref(null)
const optOuts = ref([])
const loadError = ref('')
const saveError = ref('')
const saving = ref(false)
const saved = ref(false)
const confirming = ref(null)

const dirty = computed(() => JSON.stringify(form.value) !== original.value)
const usageRows = computed(() => {
  const u = usage.value
  return [
    { label: 'This minute', used: u.minute, limit: u.minute_limit },
    { label: 'Today', used: u.day, limit: u.day_limit },
    { label: 'This month', used: u.month, limit: u.month_limit },
  ]
})

const fmtDate = (v) => (v ? new Date(v).toLocaleString() : '')

async function load() {
  loadError.value = ''
  try {
    const res = await messagingNumbersAPI.getSettings()
    const s = res.data || {}
    defaults.value = res._meta?.defaults || {}
    usage.value = res._meta?.usage || null
    // Show the wording in use: a reply left as the default shows empty.
    form.value = {
      auto_replies: !!s.auto_replies,
      stop_reply: s.stop_reply === defaults.value.stop_reply ? '' : s.stop_reply || '',
      start_reply: s.start_reply === defaults.value.start_reply ? '' : s.start_reply || '',
      help_reply: s.help_reply === defaults.value.help_reply ? '' : s.help_reply || '',
    }
    original.value = JSON.stringify(form.value)
    const oo = await messagingNumbersAPI.listOptOuts()
    optOuts.value = Array.isArray(oo.data) ? oo.data : []
  } catch (e) {
    loadError.value = e.message || 'Could not load the texting settings'
  }
}

async function save() {
  saving.value = true
  saveError.value = ''
  saved.value = false
  try {
    await messagingNumbersAPI.updateSettings(form.value)
    original.value = JSON.stringify(form.value)
    saved.value = true
  } catch (e) {
    saveError.value = e.message || 'Could not save the replies'
  } finally {
    saving.value = false
  }
}

async function removeOptOut(o) {
  try {
    await messagingNumbersAPI.deleteOptOut(o.id)
    optOuts.value = optOuts.value.filter((x) => x.id !== o.id)
  } catch (e) {
    loadError.value = e.message || 'Could not remove the opt-out'
  } finally {
    confirming.value = null
  }
}

onMounted(load)
</script>

<style scoped>
.tx { display: flex; flex-direction: column; gap: 28px; }
.tx .mono { font-family: var(--font-mono); font-size: 12px; }
.tx-section { display: flex; flex-direction: column; gap: 12px; }
.tx-title { margin: 0; font-size: 15px; font-weight: 600; }
.tx-intro { margin: 2px 0 0; font-size: 13px; color: var(--text-muted); line-height: 1.5; max-width: 70ch; }
.tx-usage { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; margin: 0; }
.tx-usage-item { border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); padding: 12px 14px; }
.tx-usage dt { font-size: 12px; color: var(--text-muted); }
.tx-usage dd { margin: 4px 0 0; display: flex; align-items: baseline; gap: 6px; }
.tx-usage strong { font-size: 20px; font-weight: 600; font-variant-numeric: tabular-nums; }
.tx-of { font-size: 12px; color: var(--text-muted); }
.tx-replies { border: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: 12px; }
.tx-replies:disabled { opacity: 0.55; }
.tx-replies textarea { resize: vertical; }
.tx-actions { display: flex; justify-content: flex-end; align-items: center; gap: 10px; }
.tx-saved { font-size: 13px; color: var(--status-good); }
.tx-empty { margin: 0; text-align: center; color: var(--text-muted); font-size: 13px; padding: 18px; border: 1px dashed var(--border-color); border-radius: var(--radius-md); }
.tx-table { width: 100%; border-collapse: collapse; font-size: 13px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); }
.tx-table th { text-align: left; font-weight: 600; font-size: 12px; color: var(--text-muted); padding: 8px 12px; border-bottom: 1px solid var(--border-color); }
.tx-table td { padding: 8px 12px; border-top: 1px solid var(--border-color); vertical-align: middle; }
.tx-row-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 6px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
@media (max-width: 640px) { .tx-usage { grid-template-columns: 1fr; } }
</style>
