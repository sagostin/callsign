<template>
  <Teleport to="body">
    <div class="sf-overlay" @click.self="close">
      <div class="sf-card" role="dialog" aria-modal="true" :aria-label="title">
        <header class="sf-head">
          <h3>{{ title }}</h3>
          <button class="sf-close" @click="close" aria-label="Close"><XIcon :size="16" /></button>
        </header>

        <div class="sf-body" :class="{ single: forwarding }">
          <div class="sf-form">
            <p v-if="!boxes.length && boxesLoaded" class="sf-warn">
              You have no fax box to send from. Ask your administrator to set one up on your extension.
            </p>

            <label class="sf-field">
              <span>From</span>
              <select v-model="boxId" :disabled="!boxes.length">
                <option v-for="b in boxes" :key="b.id" :value="b.id">{{ b.name }} · {{ b.did }}</option>
              </select>
            </label>

            <label class="sf-field">
              <span>To</span>
              <textarea v-model="to" rows="2" placeholder="Fax number. Separate several with commas."></textarea>
              <small v-if="recipientCount > 1">{{ recipientCount }} numbers: each gets its own fax</small>
            </label>

            <template v-if="!forwarding">
              <div class="sf-field">
                <span>Documents</span>
                <div
                  class="sf-drop"
                  :class="{ over: dragging }"
                  @dragover.prevent="dragging = true"
                  @dragleave="dragging = false"
                  @drop.prevent="onDrop"
                  @click="fileInput?.click()"
                  role="button"
                  tabindex="0"
                  @keydown.enter="fileInput?.click()"
                >
                  <input ref="fileInput" type="file" multiple hidden :accept="accept" @change="onPick" />
                  <UploadCloudIcon :size="20" />
                  <span>Drop files or click to choose</span>
                  <small>PDF, TIFF, PNG, JPEG or Word · up to 20 MB · 50 pages</small>
                </div>
                <ul class="sf-files" v-if="files.length">
                  <li v-for="(f, i) in files" :key="f.name + i">
                    <FileIcon :size="14" />
                    <span class="sf-fname">{{ f.name }}</span>
                    <span class="sf-fsize">{{ size(f.size) }}</span>
                    <button @click="removeFile(i)" :aria-label="'Remove ' + f.name"><XIcon :size="13" /></button>
                  </li>
                </ul>
              </div>

              <label class="sf-check">
                <input type="checkbox" v-model="useCover" /> Add a cover page
              </label>
              <div class="sf-cover" v-if="useCover">
                <label class="sf-field half"><span>To (name)</span><input v-model="cover.to" maxlength="500" /></label>
                <label class="sf-field half"><span>From (name)</span><input v-model="cover.from" maxlength="500" :placeholder="selectedBox?.caller_id_name || ''" /></label>
                <label class="sf-field"><span>Subject</span><input v-model="cover.subject" maxlength="500" /></label>
                <label class="sf-field"><span>Comments</span><textarea v-model="cover.comments" rows="3" maxlength="500"></textarea></label>
              </div>

              <details class="sf-more">
                <summary>Page options</summary>
                <label class="sf-field half">
                  <span>Paper</span>
                  <select v-model="pageSize">
                    <option value="">Automatic</option>
                    <option value="letter">US Letter</option>
                    <option value="a4">A4</option>
                  </select>
                </label>
                <label class="sf-field half" v-if="hasImage">
                  <span>Pictures</span>
                  <select v-model="fit">
                    <option value="constrain">Fit the page</option>
                    <option value="fill">Fill the page (crop)</option>
                    <option value="stretch">Stretch to the page</option>
                  </select>
                </label>
              </details>
            </template>
            <p v-else class="sf-note">Sends a copy of {{ forwardJob.label }} ({{ forwardJob.pages }} {{ forwardJob.pages === 1 ? 'page' : 'pages' }}).</p>

            <p v-if="error" class="sf-error" role="alert">{{ error }}</p>
          </div>

          <div class="sf-preview" v-if="!forwarding">
            <div class="sf-preview-head">
              <span>Preview</span>
              <span v-if="prepared">{{ prepared.pages }} {{ prepared.pages === 1 ? 'page' : 'pages' }}</span>
            </div>
            <div class="sf-preview-page">
              <p v-if="preparing" class="sf-muted">Rendering the fax…</p>
              <img v-else-if="pageImg" :src="pageImg" :alt="`Page ${page} as it will be faxed`" />
              <p v-else-if="stale && prepared" class="sf-muted">Changed since the preview. Preview again before sending.</p>
              <p v-else class="sf-muted">Add documents, then preview to see each page exactly as it will be faxed.</p>
            </div>
            <div class="sf-pager" v-if="prepared && !stale && prepared.pages > 1">
              <button @click="show(page - 1)" :disabled="page <= 1" aria-label="Previous page"><ChevronLeftIcon :size="16" /></button>
              <span>Page {{ page }} of {{ prepared.pages }}</span>
              <button @click="show(page + 1)" :disabled="page >= prepared.pages" aria-label="Next page"><ChevronRightIcon :size="16" /></button>
            </div>
          </div>
        </div>

        <footer class="sf-actions">
          <button class="sf-btn" @click="close">Cancel</button>
          <button v-if="!forwarding" class="sf-btn" @click="preview" :disabled="!files.length || preparing">
            {{ preparing ? 'Rendering…' : 'Preview' }}
          </button>
          <button class="sf-btn primary" @click="send" :disabled="!canSend || sending">
            <SendIcon :size="14" /> {{ sending ? 'Sending…' : sendLabel }}
          </button>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount, inject } from 'vue'
import {
  X as XIcon, UploadCloud as UploadCloudIcon, File as FileIcon, Send as SendIcon,
  ChevronLeft as ChevronLeftIcon, ChevronRight as ChevronRightIcon,
} from 'lucide-vue-next'
import { faxAPI } from '@/services/api'

const props = defineProps({
  // Forward an existing fax: { id, label, pages }
  forwardJob: { type: Object, default: null },
  defaultBoxId: { type: [Number, String], default: null },
})
const emit = defineEmits(['close', 'sent'])
const toast = inject('toast', null)

const accept = '.pdf,.tif,.tiff,.png,.jpg,.jpeg,.doc,.docx'
const forwarding = computed(() => !!props.forwardJob)
const title = computed(() => forwarding.value ? 'Forward fax' : 'Send a fax')

const boxes = ref([])
const boxesLoaded = ref(false)
const boxId = ref(null)
const to = ref('')
const files = ref([])
const useCover = ref(false)
const cover = ref({ to: '', from: '', subject: '', comments: '' })
const pageSize = ref('')
const fit = ref('constrain')
const dragging = ref(false)
const fileInput = ref(null)

const prepared = ref(null)
const previews = ref([])
const stale = ref(false)
const preparing = ref(false)
const sending = ref(false)
const error = ref('')
const page = ref(1)
const pageImg = ref('')

const selectedBox = computed(() => boxes.value.find(b => b.id === boxId.value))
const hasImage = computed(() => files.value.some(f => /\.(png|jpe?g)$/i.test(f.name)))
const recipientCount = computed(() => to.value.split(/[,;\n]/).map(s => s.trim()).filter(Boolean).length)
const canSend = computed(() => boxId.value && recipientCount.value > 0 &&
  (forwarding.value || (prepared.value && !stale.value)))
const sendLabel = computed(() => {
  if (forwarding.value) return 'Forward'
  if (!prepared.value || stale.value) return 'Preview first'
  return recipientCount.value > 1 ? `Send to ${recipientCount.value}` : 'Send'
})

const size = (b) => b < 1024 * 1024 ? `${Math.max(1, Math.round(b / 1024))} KB` : `${(b / 1048576).toFixed(1)} MB`
const message = (err, fallback) => err?.response?.data?.error || err?.message || fallback

onMounted(async () => {
  try {
    const res = await faxAPI.listBoxes()
    boxes.value = (res.data || []).filter(b => b.enabled !== false)
    const want = Number(props.defaultBoxId)
    boxId.value = boxes.value.find(b => b.id === want)?.id ?? boxes.value[0]?.id ?? null
  } catch (err) {
    error.value = message(err, 'Could not load your fax boxes')
  } finally {
    boxesLoaded.value = true
  }
})
onBeforeUnmount(() => { if (pageImg.value) URL.revokeObjectURL(pageImg.value) })

// Anything that changes the pages makes the preview stale.
watch([files, useCover, cover, pageSize, fit, boxId], () => { if (prepared.value) stale.value = true }, { deep: true })
watch(to, () => {
  // The cover page prints a single recipient's number.
  if (prepared.value && useCover.value) stale.value = true
})

function addFiles(list) {
  error.value = ''
  for (const f of list) {
    if (!/\.(pdf|tiff?|png|jpe?g|docx?)$/i.test(f.name)) {
      error.value = `${f.name} can't be faxed. Use a PDF, TIFF, PNG, JPEG or Word file.`
      continue
    }
    files.value.push(f)
  }
}
const onPick = (e) => { addFiles(Array.from(e.target.files || [])); e.target.value = '' }
const onDrop = (e) => { dragging.value = false; addFiles(Array.from(e.dataTransfer.files || [])) }
const removeFile = (i) => files.value.splice(i, 1)

async function preview() {
  error.value = ''
  preparing.value = true
  const fd = new FormData()
  files.value.forEach(f => fd.append('files', f))
  if (boxId.value) fd.append('fax_box_id', boxId.value)
  if (recipientCount.value === 1) fd.append('to', to.value.trim())
  if (pageSize.value) fd.append('page_size', pageSize.value)
  fd.append('fit', fit.value)
  if (useCover.value) {
    fd.append('cover_to', cover.value.to)
    fd.append('cover_from', cover.value.from)
    fd.append('cover_subject', cover.value.subject)
    fd.append('cover_comments', cover.value.comments)
  } else {
    fd.append('cover', 'false')
  }
  try {
    const res = await faxAPI.prepare(fd)
    prepared.value = res.data.prepared
    previews.value = res.data.previews || []
    stale.value = false
    await show(1)
  } catch (err) {
    prepared.value = null
    error.value = message(err, 'The document could not be turned into a fax')
  } finally {
    preparing.value = false
  }
}

async function show(n) {
  if (n < 1 || n > previews.value.length) return
  page.value = n
  try {
    const res = await faxAPI.previewPage(previews.value[n - 1])
    if (pageImg.value) URL.revokeObjectURL(pageImg.value)
    pageImg.value = URL.createObjectURL(res.data)
  } catch {
    pageImg.value = ''
  }
}

async function send() {
  error.value = ''
  sending.value = true
  try {
    const res = forwarding.value
      ? await faxAPI.forward(props.forwardJob.id, { fax_box_id: boxId.value, to: to.value })
      : await faxAPI.send({ prepared_id: prepared.value.id, fax_box_id: boxId.value, to: to.value })
    toast?.success?.(res.data?.message || 'Fax queued')
    emit('sent', res.data?.jobs || [])
    emit('close')
  } catch (err) {
    error.value = message(err, 'The fax could not be queued')
  } finally {
    sending.value = false
  }
}

function close() { emit('close') }
</script>

<style scoped>
.sf-overlay { position: fixed; inset: 0; z-index: var(--z-modal, 1000); display: flex; align-items: center; justify-content: center; background: rgba(0, 0, 0, 0.5); padding: 24px; }
.sf-card { background: var(--bg-primary, white); border-radius: var(--radius-md, 8px); width: 100%; max-width: 960px; max-height: 92vh; display: flex; flex-direction: column; overflow: hidden; }
.sf-head { display: flex; justify-content: space-between; align-items: center; padding: 14px 20px; border-bottom: 1px solid var(--border-color); }
.sf-head h3 { margin: 0; font-size: 16px; font-weight: 700; }
.sf-close { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; display: flex; }
.sf-body { flex: 1; min-height: 0; display: grid; grid-template-columns: minmax(0, 1fr) 340px; }
.sf-body.single { grid-template-columns: 1fr; }
.sf-form { padding: 16px 20px; overflow-y: auto; display: flex; flex-direction: column; gap: 12px; }
.sf-field { display: flex; flex-direction: column; gap: 4px; font-size: 13px; }
.sf-field > span { font-weight: 600; }
.sf-field small { color: var(--text-muted); font-size: 12px; }
.sf-field input, .sf-field select, .sf-field textarea { border: 1px solid var(--border-color); border-radius: var(--radius-sm, 6px); padding: 8px 10px; font: inherit; background: white; }
.sf-cover, .sf-more { display: flex; flex-wrap: wrap; gap: 10px; }
.sf-cover .sf-field, .sf-more .sf-field { flex: 1 1 100%; }
.sf-cover .sf-field.half, .sf-more .sf-field.half { flex: 1 1 calc(50% - 5px); }
.sf-more summary { flex: 1 1 100%; cursor: pointer; font-size: 13px; color: var(--text-muted); }
.sf-check { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }
.sf-drop { display: flex; flex-direction: column; align-items: center; gap: 4px; padding: 18px; border: 1px dashed var(--border-color); border-radius: var(--radius-sm, 6px); color: var(--text-muted); cursor: pointer; font-size: 13px; text-align: center; }
.sf-drop.over, .sf-drop:hover { border-color: var(--primary-color, #2563eb); color: var(--text-primary, inherit); }
.sf-drop small { font-size: 12px; }
.sf-files { list-style: none; margin: 6px 0 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }
.sf-files li { display: flex; align-items: center; gap: 8px; font-size: 13px; padding: 6px 8px; border: 1px solid var(--border-color); border-radius: 6px; }
.sf-fname { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sf-fsize { color: var(--text-muted); font-size: 12px; }
.sf-files button { background: none; border: none; cursor: pointer; color: var(--text-muted); display: flex; padding: 2px; }
.sf-warn { margin: 0; padding: 10px 12px; border-radius: 6px; background: #fef3c7; color: #92400e; font-size: 13px; }
.sf-error { margin: 0; padding: 10px 12px; border-radius: 6px; background: #fee2e2; color: #991b1b; font-size: 13px; }
.sf-note { margin: 0; font-size: 13px; color: var(--text-muted); }
.sf-preview { border-left: 1px solid var(--border-color); background: var(--bg-secondary, #f3f4f6); display: flex; flex-direction: column; min-height: 0; }
.sf-preview-head { display: flex; justify-content: space-between; padding: 10px 14px; font-size: 12px; font-weight: 600; color: var(--text-muted); text-transform: uppercase; letter-spacing: 0.04em; }
.sf-preview-page { flex: 1; min-height: 0; display: flex; align-items: center; justify-content: center; padding: 0 14px; overflow: auto; }
.sf-preview-page img { max-width: 100%; max-height: 100%; background: white; box-shadow: 0 1px 4px rgba(0, 0, 0, 0.15); image-rendering: auto; }
.sf-muted { color: var(--text-muted); font-size: 13px; text-align: center; padding: 24px; }
.sf-pager { display: flex; align-items: center; justify-content: center; gap: 12px; padding: 10px; font-size: 13px; }
.sf-pager button { background: white; border: 1px solid var(--border-color); border-radius: 6px; padding: 4px; cursor: pointer; display: flex; }
.sf-pager button:disabled { opacity: 0.4; cursor: not-allowed; }
.sf-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 12px 20px; border-top: 1px solid var(--border-color); }
.sf-btn { display: flex; align-items: center; gap: 6px; background: white; border: 1px solid var(--border-color); padding: 8px 14px; border-radius: var(--radius-sm, 6px); font-weight: 500; cursor: pointer; font-size: 13px; }
.sf-btn.primary { background: var(--primary-color, #2563eb); border-color: var(--primary-color, #2563eb); color: white; }
.sf-btn:disabled { opacity: 0.5; cursor: not-allowed; }
@media (max-width: 760px) {
  .sf-body { grid-template-columns: 1fr; }
  .sf-preview { border-left: 0; border-top: 1px solid var(--border-color); min-height: 320px; }
}
</style>
