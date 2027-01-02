<template>
  <FormPage
    title="Import Extensions" subtitle="Add people and their phones from a CSV file."
    back-to="/admin/extensions" back-label="Extensions" wide
    :saving="saving" :disabled="!plan || checking || !!stopText(plan)" :error="error"
    :save-label="plan && !stopText(plan) ? `Add ${addsText(plan)}` : 'Import'" saving-label="Importing…" @save="save"
  >
    <FormSection title="File" columns="1">
      <div class="file-row">
        <button type="button" class="btn btn-secondary" :disabled="checking || saving" @click="fileInput.click()">{{ fileName ? 'Choose another file' : 'Choose a file' }}</button>
        <input ref="fileInput" type="file" accept=".csv,.txt,.tsv,text/csv,text/plain" class="sr-only" tabindex="-1" aria-label="File with extensions" @change="readFile">
        <span v-if="fileName" class="file-name">{{ fileName }}</span>
        <button type="button" class="btn-link" @click="downloadExample">Download an example</button>
      </div>
      <details class="help">
        <summary>Columns you can use</summary>
        <dl>
          <template v-for="[name, text] in COLUMNS" :key="name"><dt>{{ name }}</dt><dd>{{ text }}</dd></template>
        </dl>
        <p>The first line names the columns, in any order. Only Extension is required. For someone's second phone, add a line with the same extension and the other MAC address.</p>
        <p>Each extension gets a SIP password of its own. Passwords in the file aren't used.</p>
      </details>
    </FormSection>

    <FormSection v-if="checking || plan" title="What will happen" columns="1">
      <p v-if="checking" class="note" role="status">Checking the file…</p>
      <template v-else>
        <div role="status">
          <p v-if="stopText(plan)" class="sum" :class="{ bad: plan.bad || plan.problems.length }">{{ stopText(plan) }}{{ plan.bad || plan.problems.length ? '. Nothing is added until then.' : '.' }}</p>
          <p v-else class="sum">{{ addsText(plan) }} will be added{{ plan.same ? `. ${plan.same} already here stay${plan.same === 1 ? 's' : ''} as ${plan.same === 1 ? 'it is' : 'they are'}.` : '.' }}</p>
        </div>
        <ul v-if="plan.problems.length" class="list bad"><li v-for="p in plan.problems" :key="p">{{ p }}.</li></ul>
        <ul v-if="plan.notes.length" class="list"><li v-for="n in plan.notes" :key="n">{{ n }}.</li></ul>
        <div v-if="plan.rows.length" class="table-wrap">
          <table class="data-table stack">
            <thead><tr><th>Extension</th><th>Name</th><th>Line</th><th>Email</th><th>Voicemail</th><th>Phone</th><th>Result</th></tr></thead>
            <tbody>
              <tr v-for="r in shown" :key="r.line">
                <td data-label="Extension">{{ r.extension || '—' }}</td>
                <td data-label="Name">{{ r.name || '—' }}<span v-if="details(r)" class="sub">{{ details(r) }}</span></td>
                <td data-label="Line">{{ r.line }}</td>
                <td data-label="Email">{{ r.action === 'add' && r.email || '—' }}</td>
                <td data-label="Voicemail">{{ r.action === 'add' ? (r.voicemail ? 'Yes' : 'No') : '—' }}</td>
                <td data-label="Phone"><template v-if="r.mac">{{ r.phone || 'No model' }}<span class="sub mac">{{ showMac(r.mac) }}</span></template><template v-else>—</template></td>
                <td data-label="Result" class="result">
                  <span v-if="!r.problems.length">{{ doesText(r) }}</span>
                  <span v-for="p in r.problems" :key="p" class="problem">{{ p }}.</span>
                  <span v-for="n in r.notes" :key="n" class="sub">{{ n }}.</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <button v-if="shown.length < plan.rows.length" type="button" class="btn-link more" @click="all = true">Show all {{ plan.rows.length }} lines</button>
      </template>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { computed, inject, ref } from 'vue'
import { useRouter } from 'vue-router'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import { extensionsAPI } from '@/services/api'
import { EXAMPLE, addsText, doesText, isWorkbook, readText, sortedRows, stopText } from '@/services/extensionImport'

const COLUMNS = [
  ['Extension', '2 to 10 digits'],
  ['Name', 'Or First name and Last name'],
  ['Email', 'For voicemail messages'],
  ['Voicemail', 'Yes or no. Yes if it’s left out'],
  ['Voicemail PIN', 'Digits. Without one, the mailbox opens only from the person’s own phone'],
  ['Profile', 'The name of an extension profile you have'],
  ['Location', 'The name of a location you have'],
  ['Site', 'The name of a site you have'],
  ['Tags', 'Put spaces between them'],
  ['Caller ID', 'The number shown on outside calls'],
  ['MAC address', 'Adds the person’s desk phone'],
  ['Phone model', 'Such as Yealink T54W, so the phone can fetch its settings'],
]
const SHOW = 50

const router = useRouter()
const toast = inject('toast', null)
const fileInput = ref(null)
const fileName = ref('')
const text = ref('')
const plan = ref(null)
const all = ref(false)
const checking = ref(false)
const saving = ref(false)
const error = ref('')

const shown = computed(() => all.value ? sortedRows(plan.value) : sortedRows(plan.value).slice(0, SHOW))
const showMac = (mac) => mac.toUpperCase().replace(/(..)(?=.)/g, '$1:')
const details = (r) => r.action === 'add' ? [r.profile, r.location, r.site, ...r.tags, r.caller_id].filter(Boolean).join(', ') : ''

const readFile = async (e) => {
  const file = e.target.files[0]
  e.target.value = ''
  if (!file) return
  error.value = ''
  plan.value = null
  fileName.value = file.name
  if (file.size > 2 * 1024 * 1024) { error.value = 'The file is larger than 2 MB'; return }
  checking.value = true
  try {
    const bytes = await file.arrayBuffer()
    if (isWorkbook(bytes)) throw new Error('That is a spreadsheet file. Save it as CSV first, then choose the CSV file')
    text.value = readText(bytes)
    all.value = false
    plan.value = (await extensionsAPI.checkImport(text.value)).data
  } catch (err) {
    error.value = err.data?.error || err.message || "The file couldn't be checked"
  } finally {
    checking.value = false
  }
}

const save = async () => {
  saving.value = true
  error.value = ''
  try {
    const { data } = await extensionsAPI.import(text.value)
    toast?.success(`${addsText(data)} added`)
    router.push('/admin/extensions')
  } catch (err) {
    // Something changed since the check: show what.
    if (err.data?.data) plan.value = err.data.data
    error.value = err.data?.error || err.message || "The file couldn't be imported"
  } finally {
    saving.value = false
  }
}

const downloadExample = () => {
  const url = URL.createObjectURL(new Blob([EXAMPLE], { type: 'text/csv' }))
  const a = document.createElement('a')
  a.href = url
  a.download = 'extensions.csv'
  a.click()
  URL.revokeObjectURL(url)
}
</script>

<style scoped>
.file-row { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; }
.file-name { font-size: var(--text-sm); overflow-wrap: anywhere; }
.help { font-size: var(--text-sm); color: var(--text-secondary); }
.help summary { cursor: pointer; width: fit-content; color: var(--primary-color); }
.help dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 20px; margin: 12px 0; }
.help dt { color: var(--text-primary); }
.help dd { margin: 0; }
.help p { margin: 0 0 8px; }
.note, .sum { margin: 0; font-size: var(--text-sm); }
.sum { font-weight: 500; }
.bad, .problem { color: var(--status-bad); }
.list { margin: 0; padding-left: 20px; font-size: var(--text-sm); }
.list:not(.bad) { color: var(--text-secondary); }
.table-wrap { overflow-x: auto; }
.sub, .problem { display: block; }
.data-table td:nth-child(2) { min-width: 130px; }
.sub { font-size: var(--text-xs); color: var(--text-muted); }
.mac { font-family: var(--font-mono); }
.result { min-width: 200px; }
.more { width: fit-content; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
</style>
