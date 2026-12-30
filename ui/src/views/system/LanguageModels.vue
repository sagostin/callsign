<template>
  <div class="lm">
    <p v-if="!tenant" class="lm-intro">
      The models CallSign asks to summarize calls and voicemail. The default serves every tenant. A self-hosted model works
      too, through any server that speaks the OpenAI chat API: give its address.
    </p>
    <ByokNote v-else :byok="byok" kind="model" />

    <div v-if="loadError" class="lm-error" role="alert">{{ loadError }}</div>
    <p v-else-if="loaded && !profiles.length" class="lm-empty">
      {{ tenant
        ? 'No language model of your own. Add your account\'s API key to send this tenant\'s transcripts there instead.'
        : 'No language models yet. Add one with an API key, or the address of a self-hosted model server, then test it.' }}
    </p>

    <article v-for="p in profiles" :key="p.id" class="lm-card" :class="{ off: !p.enabled }">
      <header class="lm-card-head">
        <div>
          <h3>{{ p.name }}</h3>
          <span class="lm-sub">{{ formatLabel(p.format) }} · {{ p.model }} · {{ host(p) }}</span>
        </div>
        <div class="lm-badges">
          <span v-if="p.is_default" class="badge badge-info">{{ tenant ? 'In use' : 'Default' }}</span>
          <span v-if="tenant && p.fallback_to_system" class="badge badge-neutral">Falls back to the system's</span>
          <span v-if="p.on_prem" class="badge badge-neutral">On our servers</span>
          <span v-if="!p.enabled" class="badge badge-neutral">Off</span>
          <span v-else-if="!p.last_tested_at" class="badge badge-neutral">Not tested</span>
          <span v-else-if="p.last_test_ok" class="badge badge-good">Working</span>
          <span v-else class="badge badge-bad">Test failed</span>
        </div>
      </header>

      <div v-if="results[p.id]" class="lm-result" :class="results[p.id].ok ? 'good' : 'bad'" role="status">
        <template v-if="results[p.id].ok">
          <strong>Summarized in {{ seconds(results[p.id].ms) }}</strong>
          <p class="lm-answer">{{ results[p.id].answer?.summary }}</p>
          <ul v-if="results[p.id].answer?.action_items?.length" class="lm-items">
            <li v-for="(a, i) in results[p.id].answer.action_items" :key="i">{{ a }}</li>
          </ul>
          <span class="text-sm text-muted">
            {{ results[p.id].model }} · {{ results[p.id].input_tokens }} tokens in, {{ results[p.id].output_tokens }} out<template
              v-if="results[p.id].answer?.sentiment"> · sounded {{ results[p.id].answer.sentiment }}</template><template
              v-if="results[p.id].fell_back"> · answered by the provider's fallback model</template>
          </span>
          <details class="lm-sample">
            <summary>The test call</summary>
            <pre>{{ results[p.id].transcript }}</pre>
          </details>
        </template>
        <template v-else>
          <strong>The test failed after {{ seconds(results[p.id].ms) }}</strong>
          <span>{{ sentence(results[p.id].error) }}</span>
        </template>
      </div>
      <p v-else-if="p.last_tested_at && !p.last_test_ok && p.last_test_error" class="lm-problem">
        Last test, {{ when(p.last_tested_at) }}: {{ sentence(p.last_test_error) }}
      </p>

      <footer class="lm-card-foot">
        <span class="text-muted text-sm">
          {{ p.max_input_tokens ? 'Up to ' + p.max_input_tokens.toLocaleString() + ' input tokens' : "The model's own input limit" }} · {{ p.timeout_sec }} s timeout
        </span>
        <div class="lm-actions">
          <button class="btn btn-secondary btn-sm" :disabled="testing === p.id" @click="test(p)">
            {{ testing === p.id ? 'Testing…' : 'Test' }}
          </button>
          <button v-if="!p.is_default && p.enabled" class="btn btn-secondary btn-sm" @click="makeDefault(p)">{{ tenant ? 'Use for this tenant' : 'Make default' }}</button>
          <button v-if="tenant && p.is_default" class="btn btn-secondary btn-sm" @click="useSystem">Use the system's instead</button>
          <button class="btn btn-secondary btn-sm" @click="openForm(p)">Edit</button>
          <button class="btn btn-secondary btn-sm" @click="toggle(p)">{{ p.enabled ? 'Turn off' : 'Turn on' }}</button>
          <button class="btn btn-secondary btn-sm lm-danger" @click="remove(p)">Delete</button>
        </div>
      </footer>
    </article>

    <div v-if="form" class="modal-overlay" @click.self="form = null">
      <div class="modal cs-form" role="dialog" aria-modal="true" aria-labelledby="lm-dlg">
        <div class="modal-header">
          <h3 id="lm-dlg" class="modal-title">{{ form.id ? 'Edit language model' : 'Add language model' }}</h3>
          <button class="btn-icon" aria-label="Close" @click="form = null"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="ff">
            <label class="ff-label" for="lm-name">Name</label>
            <input id="lm-name" v-model.trim="form.name" class="input-field" placeholder="Claude" />
          </div>
          <div class="ff">
            <label class="ff-label" for="lm-format">API format</label>
            <select id="lm-format" v-model="form.format" class="input-field" aria-describedby="lm-format-hint" @change="formatChanged">
              <option v-for="f in formats" :key="f.key" :value="f.key">{{ f.label }}</option>
            </select>
            <p id="lm-format-hint" class="ff-hint">{{ currentFormat?.covers }}</p>
          </div>
          <div class="ff">
            <label class="ff-label" for="lm-url">API address <span class="ff-opt">optional</span></label>
            <input id="lm-url" v-model.trim="form.base_url" class="input-field" :placeholder="currentFormat?.default_url"
              spellcheck="false" aria-describedby="lm-url-hint" />
            <p id="lm-url-hint" class="ff-hint">
              Empty uses {{ currentFormat?.default_url }}.<template v-if="form.format === 'openai_chat'"> For a self-hosted server,
                its address up to <code>/chat/completions</code>, such as <code>http://ollama:11434/v1</code>.</template><template
                v-if="tenant"> It must be reachable on the internet.</template>
            </p>
          </div>
          <div class="ff">
            <label class="ff-label" for="lm-key">API key <span v-if="form.has_api_key || form.base_url" class="ff-opt">optional</span></label>
            <input id="lm-key" v-model="form.api_key" type="password" class="input-field" autocomplete="new-password"
              :placeholder="form.has_api_key ? 'Saved' : ''" aria-describedby="lm-key-hint" />
            <p id="lm-key-hint" class="ff-hint">
              {{ form.has_api_key ? 'Leave empty to keep the saved key.' : 'Stored encrypted. A self-hosted server may not need one.' }}
            </p>
            <label v-if="form.has_api_key" class="form-check">
              <input v-model="form.clear_api_key" type="checkbox" />
              <span class="form-check-text"><span class="form-check-title">Remove the saved key</span></span>
            </label>
          </div>
          <div class="ff">
            <label class="ff-label" for="lm-model">Model</label>
            <input id="lm-model" v-model.trim="form.model" class="input-field" spellcheck="false"
              :placeholder="currentFormat?.default_model || 'gpt-4.1-mini, llama3.1:8b…'" aria-describedby="lm-model-hint" />
            <p id="lm-model-hint" class="ff-hint">
              {{ currentFormat?.note || 'The model needs to support JSON answers (structured output).' }}
            </p>
          </div>
          <label v-if="tenant" class="form-check">
            <input v-model="form.fallback_to_system" type="checkbox" />
            <span class="form-check-text">
              <span class="form-check-title">If it fails, use the system's</span>
              <span class="form-check-desc">
                When this account turns a call down or stops answering, the system's provider finishes the job, and it
                counts against the plan. Off, this tenant's calls go only here.
              </span>
            </span>
          </label>
          <label v-else class="form-check">
            <input v-model="form.on_prem" type="checkbox" />
            <span class="form-check-text">
              <span class="form-check-title">Runs on our own servers</span>
              <span class="form-check-desc">For tenants that mustn't send calls to an outside AI provider.</span>
            </span>
          </label>
          <details class="lm-more">
            <summary>Limits{{ form.format === 'openai_chat' ? ' and Azure' : '' }}</summary>
            <div class="lm-cols">
              <div class="ff">
                <label class="ff-label" for="lm-max">Largest input (tokens)</label>
                <input id="lm-max" v-model.number="form.max_input_tokens" type="number" min="0" class="input-field"
                  aria-describedby="lm-max-hint" />
                <p id="lm-max-hint" class="ff-hint">0 is the model's own limit. Longer calls are shortened to fit.</p>
              </div>
              <div class="ff">
                <label class="ff-label" for="lm-timeout">Timeout (seconds)</label>
                <input id="lm-timeout" v-model.number="form.timeout_sec" type="number" min="5" max="900" class="input-field" />
              </div>
            </div>
            <label v-if="form.format === 'openai_chat'" class="form-check">
              <input v-model="form.azure" type="checkbox" />
              <span class="form-check-text">
                <span class="form-check-title">Azure OpenAI</span>
                <span class="form-check-desc">Sends the key in an <code>api-key</code> header instead of <code>Authorization</code>.</span>
              </span>
            </label>
          </details>
          <p v-if="formError" class="ff-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button class="btn btn-secondary" @click="form = null">Cancel</button>
          <button class="btn btn-primary" :disabled="saving || !form.name || !form.model" @click="save">
            {{ saving ? 'Saving…' : form.id ? 'Save' : 'Add language model' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted } from 'vue'

// scope "tenant" is a tenant's own providers (Tenant Settings → AI
// providers); "system" the ones every tenant can use.
const props = defineProps({ scope: { type: String, default: 'system' } })
const tenant = computed(() => props.scope === 'tenant')
const api = computed(() => (tenant.value ? tenantSettingsAPI : systemAPI))
// For a tenant: whether its plan allows its own, and what it uses without.
const byok = ref(null)
import { X as XIcon } from 'lucide-vue-next'
import ByokNote from '../../components/settings/ByokNote.vue'
import { systemAPI, tenantSettingsAPI } from '../../services/api'

const loaded = ref(false)
const loadError = ref('')
const profiles = ref([])
const formats = ref([])
const form = ref(null)
const formError = ref('')
const saving = ref(false)
const testing = ref(null)
const results = ref({})

const currentFormat = computed(() => formats.value.find(f => f.key === form.value?.format))
const formatOf = (key) => formats.value.find(f => f.key === key)
const formatLabel = (key) => formatOf(key)?.label || key
const host = (p) => {
  try { return new URL(p.base_url || formatOf(p.format)?.default_url).host } catch { return p.base_url }
}
const seconds = (ms) => (ms / 1000).toFixed(1) + ' s'
const sentence = (s) => s ? s.charAt(0).toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.') : ''
const when = (t) => new Date(t).toLocaleString()
const errText = (e) => e?.response?.data?.error || e?.message || 'Something went wrong'

const load = async () => {
  try {
    const res = await api.value.listLLMProfiles()
    profiles.value = res.data || []
    formats.value = res._meta?.formats || []
    byok.value = res._meta?.byok || null
    loadError.value = ''
  } catch (e) {
    loadError.value = errText(e)
  } finally {
    loaded.value = true
  }
}

const openForm = (p) => {
  formError.value = ''
  const first = formats.value[0]
  form.value = p
    ? { id: p.id, name: p.name, format: p.format, base_url: p.base_url, api_key: '', clear_api_key: false, has_api_key: p.has_api_key,
        model: p.model, max_input_tokens: p.max_input_tokens, timeout_sec: p.timeout_sec, on_prem: p.on_prem, fallback_to_system: p.fallback_to_system, azure: p.auth_header === 'api-key' }
    : { id: null, name: '', format: first?.key || 'anthropic', base_url: '', api_key: '', clear_api_key: false, has_api_key: false,
        model: first?.default_model || '', max_input_tokens: 0, timeout_sec: 120, on_prem: false, fallback_to_system: false, azure: false }
}

// A new profile takes the format's suggested model, unless one was typed.
const formatChanged = () => {
  const f = form.value
  if (f.id) return
  const known = formats.value.map(x => x.default_model)
  if (!f.model || known.includes(f.model)) f.model = currentFormat.value?.default_model || ''
}

const save = async () => {
  const f = form.value
  saving.value = true
  formError.value = ''
  const body = { name: f.name, format: f.format, base_url: f.base_url, api_key: f.api_key, clear_api_key: f.clear_api_key,
    model: f.model, max_input_tokens: f.max_input_tokens || 0, timeout_sec: f.timeout_sec, on_prem: f.on_prem, fallback_to_system: f.fallback_to_system,
    auth_header: f.format === 'openai_chat' && f.azure ? 'api-key' : '' }
  try {
    if (f.id) await api.value.updateLLMProfile(f.id, body)
    else await api.value.createLLMProfile(body)
    delete results.value[f.id]
    form.value = null
    await load()
  } catch (e) {
    formError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const test = async (p) => {
  testing.value = p.id
  try {
    const res = await api.value.testLLMProfile(p.id)
    results.value = { ...results.value, [p.id]: res.data }
    await load()
  } catch (e) {
    results.value = { ...results.value, [p.id]: { ok: false, ms: 0, error: errText(e) } }
  } finally {
    testing.value = null
  }
}

const useSystem = async () => {
  try { await api.value.useSystemLLMProfile(); await load() } catch (e) { loadError.value = errText(e) }
}
const makeDefault = async (p) => {
  try { await api.value.makeDefaultLLMProfile(p.id); await load() } catch (e) { loadError.value = errText(e) }
}
const toggle = async (p) => {
  try { await api.value.updateLLMProfile(p.id, { enabled: !p.enabled }); await load() } catch (e) { loadError.value = errText(e) }
}
const remove = async (p) => {
  const note = tenant.value ? (p.is_default ? " This tenant's calls go back to the system's." : '') : p.is_default && profiles.value.length > 1 ? ' The oldest other model becomes the default.' : ''
  if (!(await askFirst(`Delete the language model "${p.name}"?${note}`, 'Delete'))) return
  try { await api.value.deleteLLMProfile(p.id); await load() } catch (e) { loadError.value = errText(e) }
}

onMounted(load)
defineExpose({ openForm, byok })
</script>

<style scoped>
.lm { display: flex; flex-direction: column; gap: var(--spacing-4); }
.lm-intro { margin: 0; max-width: 72ch; font-size: var(--text-sm); color: var(--text-secondary); }
.modal-body { display: flex; flex-direction: column; gap: var(--spacing-4); }
.lm-error { padding: var(--spacing-3) var(--spacing-4); border-radius: var(--radius-md); background: var(--status-bad-bg); color: var(--status-bad); }
.lm-empty { padding: var(--spacing-8) var(--spacing-4); text-align: center; color: var(--text-secondary); max-width: 60ch; margin: 0 auto; }
.lm-card {
  border: 1px solid var(--border-light); border-radius: var(--radius-lg); background: var(--bg-card);
  padding: var(--spacing-4) var(--spacing-5); display: flex; flex-direction: column; gap: var(--spacing-3);
}
.lm-card.off { opacity: 0.75; }
.lm-card-head { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--spacing-3); }
.lm-card-head h3 { margin: 0; font-size: var(--text-base); font-weight: var(--font-semibold); }
.lm-sub { font-size: var(--text-sm); color: var(--text-secondary); }
.lm-badges { display: flex; gap: var(--spacing-2); flex-wrap: wrap; justify-content: flex-end; }
.lm-result { display: flex; flex-direction: column; gap: var(--spacing-2); padding: var(--spacing-3); border-radius: var(--radius-md); font-size: var(--text-sm); }
.lm-result.good { background: var(--status-good-bg); }
.lm-result.bad { background: var(--status-bad-bg); color: var(--status-bad); }
.lm-answer { margin: 0; font-size: var(--text-base); color: var(--text-primary); max-width: 72ch; }
.lm-items { margin: 0; padding-left: var(--spacing-5); color: var(--text-primary); }
.lm-sample summary { cursor: pointer; color: var(--text-secondary); }
.lm-sample pre { margin: var(--spacing-2) 0 0; white-space: pre-wrap; font-family: inherit; color: var(--text-secondary); }
.lm-problem { margin: 0; padding: var(--spacing-2) var(--spacing-3); border-radius: var(--radius-md); background: var(--status-warn-bg); color: var(--status-warn); font-size: var(--text-sm); }
.lm-card-foot { display: flex; justify-content: space-between; align-items: center; gap: var(--spacing-3); flex-wrap: wrap; }
.lm-actions { display: flex; gap: var(--spacing-2); flex-wrap: wrap; justify-content: flex-end; }
.lm-danger { color: var(--status-bad); }
.lm-cols { display: grid; grid-template-columns: 1fr 1fr; gap: var(--spacing-3); }
.lm-more { display: flex; flex-direction: column; gap: var(--spacing-3); }
.lm-more[open] > summary { margin-bottom: var(--spacing-3); }
.lm-more summary { cursor: pointer; color: var(--text-secondary); font-size: var(--text-sm); }
@media (max-width: 640px) {
  .lm-cols { grid-template-columns: 1fr; }
}
</style>
