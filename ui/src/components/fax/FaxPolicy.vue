<template>
  <div class="fp">
    <!-- Dry run -->
    <section class="fp-card">
      <header class="fp-head">
        <div>
          <h3>Try a call</h3>
          <p class="fp-sub">See how a fax between two numbers would negotiate, and why.</p>
        </div>
      </header>
      <form class="fp-try" @submit.prevent="runDry">
        <label class="fp-field">
          <span>From</span>
          <input v-model="dry.from" class="input" :placeholder="locale.example" required />
        </label>
        <label class="fp-field">
          <span>To</span>
          <input v-model="dry.to" class="input" required />
        </label>
        <label class="fp-field">
          <span>Call</span>
          <select v-model="dry.call_type" class="input">
            <option value="softmodem">The PBX sends or receives</option>
            <option value="bridge">Passed to a fax machine</option>
          </select>
        </label>
        <label class="fp-field fp-narrow">
          <span>Failed attempts</span>
          <input v-model.number="dry.failed_attempts" type="number" min="0" max="10" class="input" />
        </label>
        <label class="fp-check">
          <input v-model="dry.renegotiated" type="checkbox" :disabled="!dry.failed_attempts" />
          One renegotiated
        </label>
        <button class="btn btn-primary for-viewers" type="submit" :disabled="dryBusy">Check</button>
      </form>
      <ul v-if="dryResult" class="fp-result">
        <li v-for="r in dryResult.decision.reasons" :key="r.setting">
          <span class="fp-setting">{{ settingLabel(r.setting) }}</span>
          <span class="fp-value" :class="r.value">{{ r.value }}</span>
          <span class="fp-source">{{ sourceText(r) }}</span>
        </li>
      </ul>
    </section>

    <!-- Rules -->
    <section class="fp-card">
      <header class="fp-head">
        <div>
          <h3>Rules</h3>
          <p class="fp-sub">
            The most specific rule decides each setting: a pair of numbers, then the fax number, then the caller.
            Learned rules come from failed faxes and are removed after {{ healAfter }} successes in a row.
          </p>
        </div>
        <button class="btn btn-secondary" @click="openRule()"><PlusIcon class="btn-icon" /> Add rule</button>
      </header>
      <div class="fp-scroll">
        <table class="fp-table">
          <thead>
            <tr><th>Numbers</th><th>Setting</th><th>Calls</th><th>Source</th><th></th></tr>
          </thead>
          <tbody>
            <tr v-if="!rules.length"><td colspan="5" class="fp-empty">No rules. Faxes use T.38 where offered, with ECM and V.17.</td></tr>
            <tr v-for="r in rules" :key="r.id" :class="{ off: !r.enabled }">
              <td>
                <span class="fp-num">{{ scopeText(r) }}</span>
                <div v-if="r.note" class="fp-note">{{ r.note }}</div>
              </td>
              <td class="nowrap">{{ effectText(r) }}</td>
              <td class="nowrap">{{ appliesText[r.applies_to] }}</td>
              <td>
                <span class="fp-origin" :class="r.system ? 'system' : r.origin">{{ originText(r) }}</span>
                <div v-if="r.origin === 'auto'" class="fp-note">
                  {{ r.failure_count }} {{ r.failure_count === 1 ? 'failure' : 'failures' }}<template v-if="r.expires_at"> · until {{ day(r.expires_at) }}</template>
                </div>
                <div v-if="!r.enabled" class="fp-note">Turned off</div>
              </td>
              <td class="fp-actions">
                <template v-if="r.editable">
                  <button class="btn-link" @click="openRule(r)"><PencilIcon /> Edit</button>
                  <button class="btn-link danger" @click="removeRule(r)" :aria-label="'Delete rule ' + r.id"><TrashIcon /></button>
                </template>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <!-- Learned numbers -->
    <section class="fp-card">
      <header class="fp-head">
        <div>
          <h3>Learned numbers</h3>
          <p class="fp-sub">Fax numbers whose calls failed in ways a different setting may fix.</p>
        </div>
      </header>
      <div class="fp-scroll">
        <table class="fp-table">
          <thead>
            <tr><th>Number</th><th>Failures</th><th>Successes in a row</th><th>Last failure</th><th></th></tr>
          </thead>
          <tbody>
            <tr v-if="!learning.length"><td colspan="5" class="fp-empty">Nothing learned yet.</td></tr>
            <tr v-for="h in learning" :key="h.id">
              <td class="fp-num">{{ h.number }}</td>
              <td>{{ h.failures }}</td>
              <td>{{ h.successes }}</td>
              <td class="nowrap">{{ h.last_failure_at ? when(h.last_failure_at) : '—' }}</td>
              <td class="fp-actions"><button class="btn-link" @click="forget(h)"><RotateIcon /> Forget</button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <!-- Pairs -->
    <section class="fp-card">
      <header class="fp-head">
        <div>
          <h3>Recent calls between numbers</h3>
          <p class="fp-sub">After a failed call, the next one between the same numbers tries the other T.38 setting for {{ probeMinutes }} minutes, unless a rule decides.</p>
        </div>
        <button class="btn btn-secondary" :disabled="!pairs.length" @click="clearPairs">Clear</button>
      </header>
      <div class="fp-scroll">
        <table class="fp-table">
          <thead>
            <tr><th>From</th><th>To</th><th>Last call</th><th>When</th></tr>
          </thead>
          <tbody>
            <tr v-if="!pairs.length"><td colspan="4" class="fp-empty">No recent fax calls.</td></tr>
            <tr v-for="p in pairs" :key="p.id">
              <td class="fp-num">{{ p.src }}</td>
              <td class="fp-num">{{ p.dst }}</td>
              <td>
                <span class="fp-value" :class="p.last_failed ? 'bad' : 'on'">{{ p.last_failed ? 'Failed' : 'OK' }}</span>
                {{ p.last_used_t38 ? 'on T.38' : 'on audio' }}<template v-if="p.call_type === 'bridge'"> · passed through</template>
              </td>
              <td class="nowrap">{{ when(p.updated_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <!-- Rule editor -->
    <Teleport to="body">
      <div v-if="editing" class="fp-overlay" @click.self="editing = null">
        <form class="fp-modal" role="dialog" aria-labelledby="fp-rule-title" @submit.prevent="saveRule">
          <header class="fp-modal-head">
            <h3 id="fp-rule-title">{{ editing.id ? 'Edit rule' : 'Add rule' }}</h3>
            <button type="button" class="fp-x" aria-label="Close" @click="editing = null"><XIcon /></button>
          </header>
          <div class="fp-modal-body">
            <p v-if="editing.origin === 'auto'" class="fp-warn">This rule was learned. Saving it makes it yours: it won't expire or be removed by healing.</p>
            <label class="fp-field">
              <span>Applies to</span>
              <select v-model="editing.scope" class="input">
                <option value="dst">Faxes with a number</option>
                <option value="src">Faxes from a caller</option>
                <option value="pair">Faxes between two numbers</option>
              </select>
            </label>
            <label v-if="editing.scope !== 'dst'" class="fp-field">
              <span>{{ editing.scope === 'pair' ? 'From' : 'Caller' }}</span>
              <input v-model="editing.src" class="input" :placeholder="locale.example" />
            </label>
            <label v-if="editing.scope !== 'src'" class="fp-field">
              <span>{{ editing.scope === 'pair' ? 'To' : 'Fax number' }}</span>
              <input v-model="editing.dst" class="input" />
            </label>
            <label class="fp-field">
              <span>Setting</span>
              <select v-model="editing.effect" class="input">
                <option v-for="(label, key) in effectLabels" :key="key" :value="key">{{ label }}</option>
              </select>
            </label>
            <div v-if="editing.effect === 'set_var'" class="fp-row">
              <label class="fp-field">
                <span>Variable</span>
                <input v-model="editing.var" class="input" placeholder="jitterbuffer_msec" />
              </label>
              <label class="fp-field">
                <span>Value</span>
                <input v-model="editing.value" class="input" placeholder="80:160" />
              </label>
            </div>
            <label class="fp-field">
              <span>Calls</span>
              <select v-model="editing.applies_to" class="input">
                <option value="both">All fax calls</option>
                <option value="softmodem">The PBX sends or receives</option>
                <option value="bridge">Passed to a fax machine</option>
              </select>
            </label>
            <label class="fp-field">
              <span>Note <em>optional</em></span>
              <input v-model="editing.note" class="input" maxlength="255" placeholder="Why this rule exists" />
            </label>
            <label class="fp-check"><input v-model="editing.enabled" type="checkbox" /> Rule is on</label>
            <p v-if="ruleError" class="fp-error" role="alert">{{ ruleError }}</p>
          </div>
          <footer class="fp-modal-foot">
            <button type="button" class="btn btn-secondary" @click="editing = null">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="saving">Save rule</button>
          </footer>
        </form>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, inject, onMounted } from 'vue'
import { Plus as PlusIcon, Pencil as PencilIcon, Trash2 as TrashIcon, RotateCcw as RotateIcon, X as XIcon } from 'lucide-vue-next'
import { faxAPI } from '@/services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast')

const rules = ref([])
const learning = ref([])
const pairs = ref([])
const probeMinutes = ref(15)
const healAfter = ref(3)

const effectLabels = {
  t38_off: 'T.38 off (audio only)',
  t38_on: 'T.38 on',
  ecm_off: 'ECM off',
  ecm_on: 'ECM on',
  v17_off: 'V.17 off (9600 bps max)',
  v17_on: 'V.17 on',
  set_var: 'Set a channel variable',
}
const appliesText = { both: 'All', softmodem: 'Sent or received', bridge: 'Passed through' }

const errText = (e, fallback) => e?.response?.data?.error || fallback

const load = async () => {
  try {
    const { data } = await faxAPI.getPolicy()
    rules.value = data.rules || []
    learning.value = data.learning || []
    pairs.value = data.pairs || []
    probeMinutes.value = data.probe_minutes || 15
    healAfter.value = data.heal_after || 3
  } catch (e) {
    toast?.error(errText(e, 'Could not load the negotiation rules'))
  }
}
onMounted(load)

const scopeText = (r) => {
  if (r.scope === 'pair') return `${r.src} → ${r.dst}`
  if (r.scope === 'src') return `From ${r.src}`
  return r.origin === 'auto' ? `${r.dst} (either way)` : `To ${r.dst}`
}
const effectText = (r) => r.effect === 'set_var' ? `${r.var} = ${r.value}` : (effectLabels[r.effect] || r.effect)
const originText = (r) => r.system ? 'All tenants' : (r.origin === 'auto' ? 'Learned' : 'Manual')
const settingLabel = (s) => ({ t38: 'T.38', ecm: 'ECM', v17: 'V.17' }[s] || s)
const sourceText = (r) => {
  if (r.source === 'rule') return `Rule ${r.rule_id}: ${r.detail}`
  if (r.source === 'probe') return `Trying the other setting: ${r.detail}`
  if (r.source === 'retry') return `On a retry: ${r.detail}`
  return 'Default'
}
const when = (t) => new Date(t).toLocaleString([], { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
const day = (t) => new Date(t).toLocaleDateString([], { month: 'short', day: 'numeric' })

// Dry run
const dry = ref({ from: '', to: '', call_type: 'softmodem', failed_attempts: 0, renegotiated: false })
const dryResult = ref(null)
const dryBusy = ref(false)
const runDry = async () => {
  dryBusy.value = true
  try {
    const { data } = await faxAPI.policyDryRun({ ...dry.value, renegotiated: dry.value.renegotiated && dry.value.failed_attempts > 0 })
    dryResult.value = data
  } catch (e) {
    toast?.error(errText(e, 'Could not check that call'))
  } finally {
    dryBusy.value = false
  }
}

// Rules
const editing = ref(null)
const ruleError = ref('')
const saving = ref(false)
const openRule = (r) => {
  ruleError.value = ''
  editing.value = r
    ? { ...r }
    : { scope: 'dst', src: '', dst: '', effect: 't38_off', var: '', value: '', applies_to: 'both', note: '', enabled: true }
}
const saveRule = async () => {
  saving.value = true
  ruleError.value = ''
  const r = editing.value
  const body = {
    scope: r.scope, src: r.src, dst: r.dst, effect: r.effect, var: r.var, value: r.value,
    applies_to: r.applies_to, note: r.note, enabled: r.enabled, system: !!r.system,
  }
  try {
    if (r.id) await faxAPI.updatePolicyRule(r.id, body)
    else await faxAPI.createPolicyRule(body)
    editing.value = null
    toast?.success('Rule saved')
    await load()
  } catch (e) {
    ruleError.value = errText(e, 'Could not save the rule')
  } finally {
    saving.value = false
  }
}
const removeRule = async (r) => {
  if (!(await askFirst(`Delete the rule for ${scopeText(r)}?`, 'Delete'))) return
  try {
    await faxAPI.deletePolicyRule(r.id)
    await load()
  } catch (e) {
    toast?.error(errText(e, 'Could not delete the rule'))
  }
}

const forget = async (h) => {
  if (!(await askFirst(`Forget what was learned about ${h.number}? Its learned rules are removed too.`, 'Forget'))) return
  try {
    await faxAPI.forgetPolicyNumber(h.id)
    await load()
  } catch (e) {
    toast?.error(errText(e, 'Could not forget that number'))
  }
}
const clearPairs = async () => {
  try {
    await faxAPI.clearPolicyPairs()
    await load()
  } catch (e) {
    toast?.error(errText(e, 'Could not clear the recent calls'))
  }
}
</script>

<style scoped>
.fp { display: flex; flex-direction: column; gap: 16px; }
.fp-card { background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px 20px; min-width: 0; }
.fp-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 12px; }
.fp-head h3 { margin: 0; font-size: 15px; }
.fp-sub { margin: 4px 0 0; font-size: 12px; color: var(--text-muted); max-width: 70ch; }
.fp-try { display: flex; flex-wrap: wrap; gap: 12px; align-items: flex-end; }
.fp-field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; font-weight: 500; }
.fp-try .fp-field, .fp-row .fp-field { flex: 1 1 160px; }
.fp-field em { font-style: normal; font-weight: 400; color: var(--text-muted); }
.fp-narrow { flex: 0 0 110px; }
.fp-check { display: flex; align-items: center; gap: 6px; font-size: 13px; padding-bottom: 8px; }
.fp-result { list-style: none; margin: 16px 0 0; padding: 12px 0 0; border-top: 1px solid var(--border-color); display: grid; gap: 6px; }
.fp-result li { display: grid; grid-template-columns: 140px 48px 1fr; gap: 12px; align-items: baseline; font-size: 13px; }
.fp-setting { font-weight: 600; font-family: monospace; }
.fp-value { font-size: 11px; font-weight: 600; text-transform: uppercase; color: #166534; }
.fp-value.off, .fp-value.bad { color: #991b1b; }
.fp-source { color: var(--text-muted); }
.fp-scroll { overflow-x: auto; }
.fp-table { width: 100%; border-collapse: collapse; }
.fp-table th { text-align: left; padding: 8px 10px; font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
.fp-table td { padding: 10px; border-bottom: 1px solid var(--border-color); font-size: 13px; vertical-align: top; }
.fp-table tr.off td { color: var(--text-muted); }
.fp-table .nowrap { white-space: nowrap; }
.fp-empty { text-align: center; color: var(--text-muted); padding: 20px; }
.fp-num { font-family: monospace; }
.fp-note { font-size: 12px; color: var(--text-muted); margin-top: 2px; }
.fp-origin { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 4px; background: #f1f5f9; color: #475569; }
.fp-origin.auto { background: #fef3c7; color: #92400e; }
.fp-origin.system { background: #e0e7ff; color: #3730a3; }
.fp-actions { white-space: nowrap; text-align: right; }
.fp-actions .btn-link { display: inline-flex; align-items: center; gap: 4px; margin-left: 8px; background: none; border: none; padding: 0; color: var(--primary-color); font-size: 11px; font-weight: 500; cursor: pointer; }
.fp-actions .btn-link svg { width: 12px; height: 12px; }
.fp-actions .btn-link.danger { color: #ef4444; }
.fp-overlay { position: fixed; inset: 0; background: rgba(15, 23, 42, 0.5); z-index: var(--z-modal, 1000); display: flex; align-items: center; justify-content: center; padding: 16px; }
.fp-modal { background: white; border-radius: 12px; width: 100%; max-width: 460px; max-height: 92vh; display: flex; flex-direction: column; }
.fp-modal-head { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.fp-modal-head h3 { margin: 0; font-size: 16px; }
.fp-x { background: none; border: none; cursor: pointer; color: var(--text-muted); display: flex; }
.fp-x svg { width: 18px; height: 18px; }
.fp-modal-body { padding: 16px 20px; display: flex; flex-direction: column; gap: 12px; overflow-y: auto; }
.fp-row { display: flex; gap: 12px; }
.fp-warn { margin: 0; font-size: 12px; background: #fef3c7; color: #92400e; padding: 8px 10px; border-radius: 6px; }
.fp-error { margin: 0; font-size: 12px; color: #b91c1c; }
.fp-modal-foot { display: flex; justify-content: flex-end; gap: 10px; padding: 12px 20px; border-top: 1px solid var(--border-color); }
</style>
