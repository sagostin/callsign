<template>
  <FormPage
    title="Import Contacts" subtitle="Add and update contacts from a CSV file."
    back-to="/admin/contacts" back-label="Contacts" wide
    :saving="saving" :disabled="!plan || checking || !!plan.problems.length || !doesText(plan)" :error="error"
    save-label="Import" saving-label="Importing…" @save="save"
  >
    <FormSection title="File" columns="1">
      <div class="file-row">
        <button type="button" class="btn btn-secondary" :disabled="checking || saving" @click="fileInput.click()">{{ fileName ? 'Choose another file' : 'Choose a file' }}</button>
        <input ref="fileInput" type="file" accept=".csv,.txt,.tsv,text/csv,text/plain" class="sr-only" tabindex="-1" aria-label="File with contacts" @change="readFile">
        <span v-if="fileName" class="file-name">{{ fileName }}</span>
        <button type="button" class="btn-link" @click="saveFile('contacts-example.csv', EXAMPLE)">Download an example</button>
      </div>
      <details class="help">
        <summary>Columns you can use</summary>
        <dl>
          <template v-for="[name, text] in COLUMNS" :key="name"><dt>{{ name }}</dt><dd>{{ text }}</dd></template>
        </dl>
        <p>The first line names the columns, in any order. Files exported from Google Contacts and Outlook work as they are. A file can have 5,000 lines.</p>
        <p>A line with a number you have already updates that contact. Empty cells change nothing.</p>
      </details>
    </FormSection>

    <FormSection v-if="checking || plan" title="What will happen" columns="1">
      <p v-if="checking" class="note" role="status">Checking the file…</p>
      <template v-else>
        <div role="status">
          <p v-if="plan.problems.length" class="sum bad">{{ plan.problems[0] }}.</p>
          <p v-else class="sum">{{ doesText(plan) || 'Nothing to add or change' }}{{ leavesText(plan) ? `. ${leavesText(plan)}` : '' }}.</p>
        </div>
        <ul v-if="plan.notes.length" class="list"><li v-for="n in plan.notes" :key="n">{{ n }}.</li></ul>
        <div v-if="plan.rows.length" class="table-wrap">
          <table class="data-table stack">
            <thead><tr><th>Name</th><th>Company</th><th>Numbers</th><th>Email</th><th>Line</th><th>Result</th></tr></thead>
            <tbody>
              <tr v-for="r in shown" :key="r.line">
                <td data-label="Name">{{ r.name || '—' }}</td>
                <td data-label="Company">{{ r.company || '—' }}</td>
                <td data-label="Numbers">{{ r.numbers.join(', ') || '—' }}</td>
                <td data-label="Email">{{ r.email || '—' }}</td>
                <td data-label="Line">{{ r.line }}</td>
                <td data-label="Result" class="result">
                  <span :class="{ bad: r.action === 'skip' }">{{ ACTIONS[r.action] }}</span>
                  <span v-for="n in r.notes" :key="n" class="sub">{{ n }}.</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <button v-if="shown.length < plan.rows.length" type="button" class="btn-link more" @click="all = true">Show all {{ plan.rows.length.toLocaleString() }} lines</button>
      </template>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { computed, inject, ref } from 'vue'
import { useRouter } from 'vue-router'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import { contactsAPI } from '@/services/api'
import { ACTIONS, EXAMPLE, doesText, leavesText, sortedRows } from '@/services/contacts'
import { isWorkbook, readText } from '@/services/extensionImport'
import { saveFile } from '@/utils/download'

const COLUMNS = [
  ['First name, Last name', 'Or Name'],
  ['Company', 'Enough on its own, for a contact with no person'],
  ['Title', 'Their job'],
  ['Phone, Mobile, Other phone', 'Written any way, with an extension after it if there is one'],
  ['Email', 'Enough on its own, for a contact with no number'],
  ['Notes', 'For admins. Calls and phones don’t show them'],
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

const readFile = async (e) => {
  const file = e.target.files[0]
  e.target.value = ''
  if (!file) return
  error.value = ''
  plan.value = null
  fileName.value = file.name
  if (file.size > 5 * 1024 * 1024) { error.value = 'The file is larger than 5 MB'; return }
  checking.value = true
  try {
    const bytes = await file.arrayBuffer()
    if (isWorkbook(bytes)) throw new Error('That is a spreadsheet file. Save it as CSV first, then choose the CSV file')
    text.value = readText(bytes)
    all.value = false
    plan.value = (await contactsAPI.checkImport(text.value)).data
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
    const { data } = await contactsAPI.import(text.value)
    toast?.success(doesText(data) || 'Nothing had changed')
    router.push('/admin/contacts')
  } catch (err) {
    if (err.data?.data) plan.value = err.data.data
    error.value = err.data?.error || err.message || "The file couldn't be imported"
  } finally {
    saving.value = false
  }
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
.bad { color: var(--status-bad); }
.list { margin: 0; padding-left: 20px; font-size: var(--text-sm); }
.list:not(.bad) { color: var(--text-secondary); }
.table-wrap { overflow-x: auto; }
.sub { display: block; }
.data-table td:nth-child(2) { min-width: 130px; }
.sub { font-size: var(--text-xs); color: var(--text-muted); }
.result { min-width: 200px; }
.more { width: fit-content; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
</style>
