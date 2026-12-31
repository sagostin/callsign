<template>
  <div class="sp">
    <p v-if="!tenant" class="sp-intro">
      Where CallSign sends audio to be turned into text, such as voicemail and call transcripts. The default serves every
      tenant. A self-hosted server that speaks one of these APIs works too: give its address.
    </p>
    <ByokNote v-else :byok="byok" kind="speech" />

    <div v-if="loadError" class="sp-error" role="alert">{{ loadError }}</div>
    <p v-else-if="loaded && !profiles.length" class="sp-empty">
      {{ tenant
        ? 'No speech provider of your own. Add your account\'s API key to send this tenant\'s audio there instead.'
        : 'No speech providers yet. Add one with an API key, or the address of a self-hosted transcription server, then test it.' }}
    </p>

    <article v-for="p in profiles" :key="p.id" class="sp-card" :class="{ off: !p.enabled }">
      <header class="sp-card-head">
        <div>
          <h3>{{ p.name }}</h3>
          <span class="sp-sub">{{ formatLabel(p.format) }} · {{ p.model || defaultModel(p.format) }} · {{ host(p) }}</span>
        </div>
        <div class="sp-badges">
          <span v-if="p.is_default" class="badge badge-info">{{ tenant ? 'In use' : 'Default' }}</span>
          <span v-if="tenant && p.fallback_to_system" class="badge badge-neutral">Falls back to the system's</span>
          <span v-if="p.on_prem" class="badge badge-neutral">On our servers</span>
          <span v-if="p.speaks" class="badge badge-neutral">Reads text aloud</span>
          <span v-if="p.live_streaming" class="badge badge-neutral">Streams live calls</span>
          <span v-if="!p.enabled" class="badge badge-neutral">Off</span>
          <span v-else-if="!p.last_tested_at" class="badge badge-neutral">Not tested</span>
          <span v-else-if="p.last_test_ok" class="badge badge-good">Working</span>
          <span v-else class="badge badge-bad">Test failed</span>
        </div>
      </header>

      <div v-if="results[p.id]" class="sp-result" :class="results[p.id].ok ? 'good' : 'bad'" role="status">
        <template v-if="results[p.id].ok">
          <strong>Heard in {{ seconds(results[p.id].ms) }}</strong>
          <q>{{ results[p.id].text }}</q>
          <span class="text-sm text-muted">
            The sample says: “{{ results[p.id].expected }}”<template v-if="results[p.id].language"> · language {{ results[p.id].language }}</template>
          </span>
        </template>
        <template v-else>
          <strong>The test failed after {{ seconds(results[p.id].ms) }}</strong>
          <span>{{ sentence(results[p.id].error) }}</span>
        </template>
      </div>
      <p v-else-if="p.last_tested_at && !p.last_test_ok && p.last_test_error" class="sp-problem">
        Last test, {{ when(p.last_tested_at) }}: {{ sentence(p.last_test_error) }}
      </p>

      <footer class="sp-card-foot">
        <span class="text-muted text-sm">
          {{ p.language ? 'Language ' + p.language : 'Detects the language' }} · up to {{ p.max_file_mb }} MB · {{ p.timeout_sec }} s timeout
        </span>
        <div class="sp-actions">
          <button v-if="p.speaks && p.enabled" class="btn btn-secondary btn-sm" :disabled="hearing === p.id" @click="hear(p)">
            {{ hearing === p.id ? 'Speaking…' : 'Hear its voice' }}
          </button>
          <button class="btn btn-secondary btn-sm" :disabled="testing === p.id" @click="test(p)">
            {{ testing === p.id ? 'Testing…' : 'Test' }}
          </button>
          <button v-if="!p.is_default && p.enabled" class="btn btn-secondary btn-sm" @click="makeDefault(p)">{{ tenant ? 'Use for this tenant' : 'Make default' }}</button>
          <button v-if="tenant && p.is_default" class="btn btn-secondary btn-sm" @click="useSystem">Use the system's instead</button>
          <button class="btn btn-secondary btn-sm" @click="openForm(p)">Edit</button>
          <button class="btn btn-secondary btn-sm" @click="toggle(p)">{{ p.enabled ? 'Turn off' : 'Turn on' }}</button>
          <button class="btn btn-secondary btn-sm sp-danger" @click="remove(p)">Delete</button>
        </div>
      </footer>
    </article>

    <div v-if="form" class="modal-overlay" @click.self="form = null">
      <div class="modal cs-form" role="dialog" aria-modal="true" aria-labelledby="sp-dlg">
        <div class="modal-header">
          <h3 id="sp-dlg" class="modal-title">{{ form.id ? 'Edit speech provider' : 'Add speech provider' }}</h3>
          <button class="btn-icon" aria-label="Close" @click="form = null"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="ff">
            <label class="ff-label" for="sp-name">Name</label>
            <input id="sp-name" v-model.trim="form.name" class="input-field" placeholder="Whisper (on site)" />
          </div>
          <div class="ff">
            <label class="ff-label" for="sp-format">API format</label>
            <select id="sp-format" v-model="form.format" class="input-field" aria-describedby="sp-format-hint">
              <option v-for="f in formats" :key="f.key" :value="f.key">{{ f.label }}</option>
            </select>
            <p id="sp-format-hint" class="ff-hint">{{ currentFormat?.covers }}</p>
          </div>
          <div class="ff">
            <label class="ff-label" for="sp-url">API address <span class="ff-opt">optional</span></label>
            <input id="sp-url" v-model.trim="form.base_url" class="input-field" :placeholder="currentFormat?.default_url"
              spellcheck="false" aria-describedby="sp-url-hint" />
            <p id="sp-url-hint" class="ff-hint">Empty uses {{ currentFormat?.default_url }}. For a self-hosted server, its address up to the API's paths (often ending in <code>/v1</code>).<template v-if="tenant"> It must be reachable on the internet.</template></p>
          </div>
          <div class="ff">
            <label class="ff-label" for="sp-key">API key <span v-if="form.has_api_key || form.base_url" class="ff-opt">optional</span></label>
            <input id="sp-key" v-model="form.api_key" type="password" class="input-field" autocomplete="new-password"
              :placeholder="form.has_api_key ? 'Saved' : ''" aria-describedby="sp-key-hint" />
            <p id="sp-key-hint" class="ff-hint">
              {{ form.has_api_key ? 'Leave empty to keep the saved key.' : 'Stored encrypted. A self-hosted server may not need one.' }}
            </p>
            <label v-if="form.has_api_key" class="form-check">
              <input v-model="form.clear_api_key" type="checkbox" />
              <span class="form-check-text"><span class="form-check-title">Remove the saved key</span></span>
            </label>
          </div>
          <div class="sp-cols">
            <div class="ff">
              <label class="ff-label" for="sp-model">Model <span class="ff-opt">optional</span></label>
              <input id="sp-model" v-model.trim="form.model" class="input-field" :placeholder="currentFormat?.default_model" spellcheck="false" />
            </div>
            <div class="ff">
              <label class="ff-label" for="sp-lang">Language <span class="ff-opt">optional</span></label>
              <input id="sp-lang" v-model.trim="form.language" class="input-field" placeholder="Detect" spellcheck="false" aria-describedby="sp-lang-hint" />
              <p id="sp-lang-hint" class="ff-hint">A code such as <code>en</code>. Empty detects it.</p>
            </div>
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
          <label class="form-check">
            <input v-model="form.live_streaming" type="checkbox" />
            <span class="form-check-text">
              <span class="form-check-title">Stream live calls</span>
              <span class="form-check-desc">
                Captions follow speech within about a second, using the provider's real-time interface
                ({{ streamingNote(form.format) }}). Off, each pause in speech is sent as an upload, a few seconds
                behind. Self-hosted Whisper servers only take uploads, so leave it off for them.
              </span>
            </span>
          </label>
          <label class="form-check">
            <input v-model="form.speaks" type="checkbox" />
            <span class="form-check-text">
              <span class="form-check-title">Also reads text aloud</span>
              <span class="form-check-desc">
                Greetings, recordings, menus and other spoken text can use its voices. The text is sent to this provider. Menus use it once a voice is picked under Call and voicemail defaults, or on a menu step.
              </span>
            </span>
          </label>
          <div v-if="form.speaks" class="sp-cols">
            <div class="ff">
              <label class="ff-label" for="sp-voice">Voice <span class="ff-opt">optional</span></label>
              <input id="sp-voice" v-model.trim="form.voice" class="input-field" list="sp-voices" spellcheck="false"
                :placeholder="currentSpeak?.voice" aria-describedby="sp-voice-hint" />
              <datalist id="sp-voices">
                <option v-for="v in formVoices" :key="v.voice_id" :value="v.voice_id">{{ v.name }}</option>
              </datalist>
              <p id="sp-voice-hint" class="ff-hint">The voice used unless a greeting picks another. Any voice ID the account has works.</p>
            </div>
            <div v-if="form.format !== 'deepgram'" class="ff">
              <label class="ff-label" for="sp-speak-model">Speaking model <span class="ff-opt">optional</span></label>
              <input id="sp-speak-model" v-model.trim="form.speak_model" class="input-field" spellcheck="false" :placeholder="currentSpeak?.model" />
            </div>
          </div>
          <details class="sp-more">
            <summary>Limits{{ form.format === 'openai' ? ' and Azure' : '' }}</summary>
            <div class="sp-cols">
              <div class="ff">
                <label class="ff-label" for="sp-max">Largest file (MB)</label>
                <input id="sp-max" v-model.number="form.max_file_mb" type="number" min="1" max="2000" class="input-field" />
              </div>
              <div class="ff">
                <label class="ff-label" for="sp-timeout">Timeout (seconds)</label>
                <input id="sp-timeout" v-model.number="form.timeout_sec" type="number" min="5" max="900" class="input-field" />
              </div>
            </div>
            <label v-if="form.format === 'openai'" class="form-check">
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
          <button class="btn btn-primary" :disabled="saving || !form.name" @click="save">
            {{ saving ? 'Saving…' : form.id ? 'Save' : 'Add provider' }}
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
const defaultModel = (key) => formatOf(key)?.default_model || ''
const host = (p) => {
  try { return new URL(p.base_url || formatOf(p.format)?.default_url).host } catch { return p.base_url }
}
const seconds = (ms) => (ms / 1000).toFixed(1) + ' s'
const sentence = (s) => s ? s.charAt(0).toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.') : ''
const when = (t) => new Date(t).toLocaleString()
const errText = (e) => e?.response?.data?.error || e?.message || 'Something went wrong'

// Speaking: each format's default voice and model, and the voices to offer.
const speakFormats = ref({})
const currentSpeak = computed(() => speakFormats.value[form.value?.format])
const accountVoices = ref([]) // an ElevenLabs profile's own voices, when editing one
const formVoices = computed(() => (accountVoices.value.length && form.value?.format === 'elevenlabs')
  ? accountVoices.value : currentSpeak.value?.voices || [])

// hear plays a sample sentence in the profile's voice.
const hearing = ref(null)
const hear = async (p) => {
  hearing.value = p.id
  try {
    const res = await api.value.speakSpeechProfile(p.id)
    const url = URL.createObjectURL(res.data)
    const a = new Audio(url)
    a.onended = () => URL.revokeObjectURL(url)
    await a.play()
  } catch (e) {
    let msg = e?.message
    const blob = e?.response?.data
    if (blob instanceof Blob) {
      try { msg = JSON.parse(await blob.text()).error || msg } catch { /* not JSON */ }
    }
    loadError.value = `${p.name} couldn't speak: ${sentence(msg || 'Something went wrong')}`
  } finally {
    hearing.value = null
  }
}

const load = async () => {
  try {
    const res = await api.value.listSpeechProfiles()
    profiles.value = res.data || []
    formats.value = res._meta?.formats || []
    speakFormats.value = res._meta?.speak || {}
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
  accountVoices.value = []
  if (p?.id && p.format === 'elevenlabs') {
    api.value.speechProfileVoices(p.id).then((r) => { accountVoices.value = r.data || [] }).catch(() => {})
  }
  form.value = p
    ? { id: p.id, name: p.name, format: p.format, base_url: p.base_url, api_key: '', clear_api_key: false, has_api_key: p.has_api_key,
        model: p.model, language: p.language, max_file_mb: p.max_file_mb, timeout_sec: p.timeout_sec, on_prem: p.on_prem, fallback_to_system: p.fallback_to_system,
        speaks: p.speaks, voice: p.voice, speak_model: p.speak_model, azure: p.auth_header === 'api-key', live_streaming: p.live_streaming }
    : { id: null, name: '', format: formats.value[0]?.key || 'openai', base_url: '', api_key: '', clear_api_key: false, has_api_key: false,
        model: '', language: '', max_file_mb: 25, timeout_sec: 120, on_prem: false, fallback_to_system: false,
        speaks: false, voice: '', speak_model: '', azure: false, live_streaming: false }
}

// The model each format's real-time interface uses, for the form's note.
const streamingNote = (format) => ({
  deepgram: 'the profile\'s model',
  openai: 'gpt-live-transcribe, unless the model is a real-time one',
  elevenlabs: 'scribe_v2_realtime, unless the model is a real-time one',
}[format] || 'the profile\'s model')

const save = async () => {
  const f = form.value
  saving.value = true
  formError.value = ''
  const body = { name: f.name, format: f.format, base_url: f.base_url, api_key: f.api_key, clear_api_key: f.clear_api_key,
    model: f.model, language: f.language, max_file_mb: f.max_file_mb, timeout_sec: f.timeout_sec, on_prem: f.on_prem, fallback_to_system: f.fallback_to_system,
    speaks: f.speaks, voice: f.voice, speak_model: f.format === 'deepgram' ? '' : f.speak_model, live_streaming: f.live_streaming,
    auth_header: f.format === 'openai' && f.azure ? 'api-key' : '' }
  try {
    if (f.id) await api.value.updateSpeechProfile(f.id, body)
    else await api.value.createSpeechProfile(body)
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
    const res = await api.value.testSpeechProfile(p.id)
    results.value = { ...results.value, [p.id]: res.data }
    await load()
  } catch (e) {
    results.value = { ...results.value, [p.id]: { ok: false, ms: 0, error: errText(e) } }
  } finally {
    testing.value = null
  }
}

const useSystem = async () => {
  try { await api.value.useSystemSpeechProfile(); await load() } catch (e) { loadError.value = errText(e) }
}
const makeDefault = async (p) => {
  try { await api.value.makeDefaultSpeechProfile(p.id); await load() } catch (e) { loadError.value = errText(e) }
}
const toggle = async (p) => {
  try { await api.value.updateSpeechProfile(p.id, { enabled: !p.enabled }); await load() } catch (e) { loadError.value = errText(e) }
}
const remove = async (p) => {
  const note = tenant.value ? (p.is_default ? " This tenant's calls go back to the system's." : '') : p.is_default && profiles.value.length > 1 ? ' The oldest other provider becomes the default.' : ''
  if (!(await askFirst(`Delete the speech provider "${p.name}"?${note}`, 'Delete'))) return
  try { await api.value.deleteSpeechProfile(p.id); await load() } catch (e) { loadError.value = errText(e) }
}

onMounted(load)
defineExpose({ openForm, byok })
</script>

<style scoped>
.sp { display: flex; flex-direction: column; gap: var(--spacing-4); }
.sp-intro { margin: 0; max-width: 72ch; font-size: var(--text-sm); color: var(--text-secondary); }
.modal-body { display: flex; flex-direction: column; gap: var(--spacing-4); }
.sp-error { padding: var(--spacing-3) var(--spacing-4); border-radius: var(--radius-md); background: var(--status-bad-bg); color: var(--status-bad); }
.sp-empty { padding: var(--spacing-8) var(--spacing-4); text-align: center; color: var(--text-secondary); max-width: 60ch; margin: 0 auto; }
.sp-card {
  border: 1px solid var(--border-light); border-radius: var(--radius-lg); background: var(--bg-card);
  padding: var(--spacing-4) var(--spacing-5); display: flex; flex-direction: column; gap: var(--spacing-3);
}
.sp-card.off { opacity: 0.75; }
.sp-card-head { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--spacing-3); }
.sp-card-head h3 { margin: 0; font-size: var(--text-base); font-weight: var(--font-semibold); }
.sp-sub { font-size: var(--text-sm); color: var(--text-secondary); }
.sp-badges { display: flex; gap: var(--spacing-2); }
.sp-result { display: flex; flex-direction: column; gap: var(--spacing-1); padding: var(--spacing-3); border-radius: var(--radius-md); font-size: var(--text-sm); }
.sp-result.good { background: var(--status-good-bg); }
.sp-result.bad { background: var(--status-bad-bg); color: var(--status-bad); }
.sp-result q { font-size: var(--text-base); color: var(--text-primary); }
.sp-problem { margin: 0; padding: var(--spacing-2) var(--spacing-3); border-radius: var(--radius-md); background: var(--status-warn-bg); color: var(--status-warn); font-size: var(--text-sm); }
.sp-card-foot { display: flex; justify-content: space-between; align-items: center; gap: var(--spacing-3); flex-wrap: wrap; }
.sp-actions { display: flex; gap: var(--spacing-2); flex-wrap: wrap; justify-content: flex-end; }
.sp-danger { color: var(--status-bad); }
.sp-cols { display: grid; grid-template-columns: 1fr 1fr; gap: var(--spacing-3); }
.sp-more { display: flex; flex-direction: column; gap: var(--spacing-3); }
.sp-more[open] > summary { margin-bottom: var(--spacing-3); }
.sp-more summary { cursor: pointer; color: var(--text-secondary); font-size: var(--text-sm); }
@media (max-width: 640px) {
  .sp-cols { grid-template-columns: 1fr; }
}
</style>
