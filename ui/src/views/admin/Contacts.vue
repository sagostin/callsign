<template>
  <div class="view-container">
    <div class="view-header">
      <div class="header-content">
        <h2>Contacts</h2>
        <p class="text-muted text-sm">Everyone in the company sees these, and their names show on calls.</p>
      </div>
      <div class="head-actions">
        <button v-if="all" class="btn-secondary" :disabled="exporting" @click="exportFile">{{ exporting ? 'Exporting…' : 'Export' }}</button>
        <button class="btn-secondary for-managers" @click="$router.push('/admin/contacts/import')">Import</button>
        <button class="btn-primary" @click="$router.push('/admin/contacts/new')">New Contact</button>
      </div>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>

    <div v-if="phones" class="phones">
      <label class="switch">
        <input type="checkbox" :checked="phones.on_phones" :disabled="savingPhones" aria-label="Show on desk phones" aria-describedby="ct-phones" @change="togglePhones">
        <span class="slider round"></span>
      </label>
      <div>
        <strong>Show on desk phones</strong>
        <p id="ct-phones">{{ phonesText }}</p>
      </div>
    </div>

    <div v-if="all || search" class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-box-icon" />
        <input v-model="search" type="search" class="search-box-input" placeholder="Search names, companies and numbers" aria-label="Search contacts">
      </div>
      <button v-if="total > 1" class="btn-link danger" @click="removeAll">Delete {{ search ? 'these' : 'all' }} {{ total.toLocaleString() }}</button>
    </div>

    <div v-if="!loading && !loadError && !all && !search" class="empty-state">
      <h3>No contacts yet</h3>
      <p>Add the people and companies you talk to, or import them from a spreadsheet saved as CSV.</p>
      <button class="btn-primary" @click="$router.push('/admin/contacts/import')">Import contacts</button>
    </div>
    <template v-else-if="!loadError">
      <div class="table-wrap">
        <table class="data-table stack">
          <thead><tr><th>Name</th><th>Company</th><th>Phone</th><th>Mobile</th><th>Email</th><th><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="c in contacts" :key="c.id">
              <td data-label="Name"><strong>{{ labelOf(c) || '—' }}</strong><span v-if="c.title" class="sub">{{ c.title }}</span></td>
              <td data-label="Company">{{ c.company || '—' }}</td>
              <td data-label="Phone">{{ c.phone || c.phone_alt || '—' }}</td>
              <td data-label="Mobile">{{ c.mobile_phone || '—' }}</td>
              <td data-label="Email" class="email">{{ c.email || '—' }}</td>
              <td class="actions">
                <button class="btn-link" :aria-label="`Edit ${labelOf(c)}`" @click="$router.push(`/admin/contacts/${c.id}`)">Edit</button>
                <button class="btn-link danger" :aria-label="`Delete ${labelOf(c)}`" @click="remove(c)">Delete</button>
              </td>
            </tr>
            <tr v-if="!contacts.length"><td colspan="6">{{ loading ? 'Loading…' : `No contact matches “${search}”.` }}</td></tr>
          </tbody>
        </table>
      </div>
      <div v-if="pages > 1" class="pager">
        <span>{{ ((page - 1) * LIMIT + 1).toLocaleString() }} to {{ ((page - 1) * LIMIT + contacts.length).toLocaleString() }} of {{ total.toLocaleString() }}</span>
        <div>
          <button class="btn-secondary" :disabled="page === 1" @click="page--">Previous</button>
          <button class="btn-secondary" :disabled="page >= pages" @click="page++">Next</button>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Search as SearchIcon } from 'lucide-vue-next'
import { askFirst } from '@/composables/useAsk'
import { contactsAPI } from '@/services/api'
import { labelOf } from '@/services/contacts'
import { saveFile } from '@/utils/download'

const LIMIT = 50
const toast = inject('toast', null)
const route = useRoute()
const router = useRouter()

const contacts = ref([])
const total = ref(0) // that match the search
const all = ref(false) // there is at least one
const search = ref(String(route.query.search || ''))
const page = ref(Math.max(1, Number(route.query.page) || 1))
const loading = ref(true)
const loadError = ref('')
const exporting = ref(false)
const pages = computed(() => Math.max(1, Math.ceil(total.value / LIMIT)))

let asked = 0 // only the latest answer counts
const load = async () => {
  const mine = ++asked
  loading.value = true
  try {
    const res = await contactsAPI.list({ search: search.value.trim(), page: page.value, limit: LIMIT })
    if (mine !== asked) return
    contacts.value = res.data
    total.value = res._meta?.total || 0
    if (total.value || !search.value.trim()) all.value = total.value > 0
    loadError.value = ''
    if (page.value > pages.value) page.value = pages.value
  } catch (err) {
    if (mine === asked) loadError.value = err.message || "The contacts couldn't be loaded"
  } finally {
    if (mine === asked) loading.value = false
  }
}

// The search and the page are in the address, for coming back to.
const show = () => {
  router.replace({ query: { ...(search.value.trim() && { search: search.value.trim() }), ...(page.value > 1 && { page: page.value }) } })
  load()
}
let typing = null
watch(search, () => {
  clearTimeout(typing)
  typing = setTimeout(() => { if (page.value !== 1) page.value = 1; else show() }, 250)
})
watch(page, show)
onBeforeUnmount(() => clearTimeout(typing))

const remove = async (c) => {
  if (!(await askFirst(`Delete "${labelOf(c)}"? The name no longer shows on calls.`, 'Delete'))) return
  try {
    await contactsAPI.delete(c.id)
    toast?.success('Contact deleted')
    load()
  } catch (err) {
    toast?.error(err.message, "The contact couldn't be deleted")
  }
}

const removeAll = async () => {
  const what = { search: search.value.trim(), count: total.value }
  const n = what.count === 1 ? '1 contact' : `${what.count.toLocaleString()} contacts`
  if (!(await askFirst(`Delete ${n}? ${what.search ? `That is every contact matching “${what.search}”.` : 'That is all of them.'} Export them first if you may want them back.`, `Delete ${n}`))) return
  try {
    await contactsAPI.deleteMatching(what)
    toast?.success(`${n} deleted`)
    search.value = ''
    page.value = 1
    load()
  } catch (err) {
    toast?.error(err.message, "The contacts couldn't be deleted")
    load()
  }
}

const exportFile = async () => {
  exporting.value = true
  try {
    saveFile('contacts.csv', (await contactsAPI.export({ search: search.value.trim() })).data)
  } catch (err) {
    toast?.error(err.message, "The contacts couldn't be exported")
  } finally {
    exporting.value = false
  }
}

const phones = ref(null)
const savingPhones = ref(false)
const phonesText = computed(() => {
  if (phones.value.on_phones && !phones.value.provisioning) return 'Phones can’t fetch them: provisioning is off for this company.'
  return 'Yealink, Grandstream, Polycom and Snom phones load them when they next fetch their settings. Anyone who can use one of these phones can read them.'
})
const togglePhones = async (e) => {
  savingPhones.value = true
  try {
    phones.value = (await contactsAPI.setPhonebook(e.target.checked)).data
    toast?.success(phones.value.on_phones ? 'Restart the phones to load the contacts now' : 'Phones drop the contacts when they next fetch their settings')
  } catch (err) {
    e.target.checked = phones.value.on_phones
    toast?.error(err.message, "That couldn't be saved")
  } finally {
    savingPhones.value = false
  }
}

onMounted(() => {
  load()
  contactsAPI.phonebook().then((r) => { phones.value = r.data }).catch(() => {})
})
</script>

<style scoped>
.head-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.phones { display: flex; gap: 12px; align-items: flex-start; margin-bottom: 20px; font-size: var(--text-sm); }
.phones .switch { flex-shrink: 0; }
.phones p { margin: 2px 0 0; color: var(--text-secondary); max-width: 70ch; }
.table-wrap { overflow-x: auto; }
.sub { display: block; font-size: var(--text-xs); color: var(--text-muted); }
.email { overflow-wrap: anywhere; }
.actions { white-space: nowrap; text-align: right; }
.actions .btn-link + .btn-link { margin-left: 12px; }
.pager { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 12px; margin-top: 12px; font-size: var(--text-sm); color: var(--text-secondary); }
.pager div { display: flex; gap: 8px; }
.empty-state { text-align: center; padding: 48px 20px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
</style>
