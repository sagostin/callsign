<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Signed In</h2>
      <p class="text-muted text-sm">Phones and apps that are signed in now and can take calls. A desk phone shows once for each of its lines.</p>
    </div>
    <button class="btn-secondary" type="button" :disabled="loading" @click="load">Refresh</button>
  </div>

  <p v-if="error" class="notice bad" role="alert">{{ error }}</p>
  <p v-else-if="!live" class="notice" role="status">The phone system isn't connected right now, so this list can't be read.</p>

  <div class="filter-bar">
    <div class="search-box">
      <Search class="search-box-icon" />
      <input v-model="search" type="search" class="search-box-input" aria-label="Search" placeholder="Search name, phone or address">
    </div>
    <span v-if="live && !loading" class="text-muted text-sm">{{ rows.length }} signed in</span>
  </div>

  <DataTable :columns="columns" :data="found" actions :loading="loading" :filtered="!!search && rows.length > 0"
    empty="Nothing is signed in. Phones show here once they have connected with their extension's password.">
    <template #name="{ row }">
      <router-link v-if="row.device_id && !row.extension" :to="`/admin/devices/${row.device_id}`">{{ row.user }}</router-link>
      <span v-else>{{ row.name || row.user }}</span>
    </template>
    <template #what="{ row }">
      <span class="what">
        <router-link v-if="row.device_id" :to="`/admin/devices/${row.device_id}`">{{ row.what }}</router-link>
        <span v-else>{{ row.what }}</span>
        <small class="text-muted">{{ row.agent && row.agent !== 'unknown' ? row.agent : 'Unknown software' }}</small>
      </span>
    </template>
    <template #address="{ row }">
      <span class="what">
        <span class="mono">{{ row.address }}</span>
        <small class="text-muted">{{ row.how }}</small>
      </span>
    </template>
    <template #expires_sec="{ value }">{{ value > 0 ? `in ${left(value)}` : 'any moment' }}</template>
    <template #actions="{ row }">
      <button class="btn-link" type="button" @click="ask(row)">Sign out</button>
    </template>
  </DataTable>

  <dialog ref="box" class="so" aria-labelledby="so-title" @close="target = null">
    <form v-if="target" @submit.prevent="signOut">
      <h2 id="so-title">Sign out {{ target.what }}?</h2>
      <p class="so-text">{{ target.name || target.user }}, from {{ target.address }}. A call it's on goes on.</p>
      <fieldset v-if="target.can_keep_out">
        <legend class="sr-only">How</legend>
        <label class="so-pick">
          <input v-model="keepOut" type="radio" name="so-how" :value="false">
          <span><strong>Sign out</strong><small>It signs in again by itself within a few minutes, if it's still on and has the right password.</small></span>
        </label>
        <label class="so-pick">
          <input v-model="keepOut" type="radio" name="so-how" :value="true">
          <span><strong>Sign out and keep it out</strong><small>{{ keepOutText }}</small></span>
        </label>
      </fieldset>
      <p v-else class="so-text">
        This phone gets its settings from here, so it signs in again by itself within a few minutes. To keep it out,
        <router-link :to="`/admin/devices/${target.device_id}`">remove its line or the device</router-link>.
      </p>
      <p v-if="failed" class="so-error" role="alert">{{ failed }}</p>
      <div class="so-buttons">
        <button type="button" class="btn-secondary" @click="box.close()">Cancel</button>
        <button type="submit" class="btn-danger" :disabled="busy">Sign out</button>
      </div>
    </form>
  </dialog>
</template>

<script setup>
import { computed, inject, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { Search } from 'lucide-vue-next'
import DataTable from '@/components/common/DataTable.vue'
import { signedInAPI } from '@/services/api'

const toast = inject('toast', null)

const columns = [
  { key: 'name', label: 'Extension', sortable: true },
  { key: 'what', label: 'Phone or app', sortable: true },
  { key: 'address', label: 'Address', sortable: true },
  { key: 'expires_sec', label: 'Renews', sortable: true },
]
const kinds = { desk: 'Desk phone', softphone: 'Softphone', mobile: 'Mobile app', phone: 'Phone set up by hand' }

const rows = ref([])
const live = ref(true)
const loading = ref(true)
const error = ref('')
const search = ref('')

const found = computed(() => {
  const words = search.value.toLowerCase().split(/\s+/).filter(Boolean)
  return rows.value.filter((r) => {
    const text = `${r.name} ${r.user} ${r.what} ${r.agent} ${r.address} ${r.how}`.toLowerCase()
    return words.every((w) => text.includes(w))
  })
})

const how = (t) => ({ TLS: 'TLS, encrypted', WSS: 'Browser, encrypted', WS: 'Browser' }[t] || t)
const left = (s) => (s < 90 ? `${s} s` : `${Math.round(s / 60)} min`)

async function load() {
  try {
    const res = await signedInAPI.list()
    live.value = res._meta.live
    rows.value = res.data.map((r) => ({
      ...r,
      id: r.call_id,
      what: r.kind === 'desk' || r.kind === 'phone' ? r.label || kinds[r.kind] : r.label ? `${kinds[r.kind]}, ${r.label}` : kinds[r.kind],
      address: r.port ? `${r.ip}:${r.port}` : r.ip,
      how: how(r.transport),
    }))
    error.value = ''
  } catch (e) {
    error.value = e.message || "Couldn't list what's signed in"
  } finally {
    loading.value = false
  }
}
let timer
onMounted(() => {
  load()
  timer = setInterval(() => { if (!document.hidden) load() }, 15000)
})
onBeforeUnmount(() => clearInterval(timer))

const box = ref(null)
const target = ref(null)
const keepOut = ref(false)
const busy = ref(false)
const failed = ref('')
const isApp = computed(() => ['softphone', 'mobile'].includes(target.value?.kind))
const keepOutText = computed(() => {
  if (isApp.value) return 'Also ends their portal sign-ins everywhere, so they have to sign in again with their password.'
  const others = rows.value.filter((r) => r.user === target.value.user && r.kind === 'phone' && r.id !== target.value.id).length
  return `Also changes the phone password of ${target.value.extension}. Desk phones set up here fetch the new one. ` +
    (others ? `${others} other phone${others === 1 ? '' : 's'} set up by hand will stop working too, until you` : 'To let a phone set up by hand in again,') +
    " generate a password on the extension's page and type it into the phone."
})

async function ask(row) {
  target.value = row
  keepOut.value = false
  failed.value = ''
  await nextTick()
  box.value.showModal()
}

async function signOut() {
  busy.value = true
  failed.value = ''
  try {
    const res = await signedInAPI.signOut(target.value.id, keepOut.value)
    box.value.close()
    toast?.success(res.data.message)
    await load()
  } catch (e) {
    failed.value = e.message || "Couldn't sign it out"
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; gap: var(--spacing-md); flex-wrap: wrap; margin-bottom: var(--spacing-lg); }
.filter-bar { align-items: center; margin-bottom: 16px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: var(--text-xs); font-weight: 500; cursor: pointer; }
.notice { padding: 10px 14px; margin-bottom: 16px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: #fff; font-size: var(--text-sm); }
.notice.bad { color: var(--status-bad); }
.what { display: flex; flex-direction: column; gap: 2px; overflow-wrap: anywhere; }
.what small { font-size: 12px; }
.mono { font-family: var(--font-mono, monospace); font-size: 13px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }

.so { width: 440px; max-width: calc(100vw - 32px); margin: auto; padding: 22px 24px 20px; border: none; border-radius: var(--radius-md, 8px); background: #fff; color: var(--text-primary); box-shadow: 0 20px 60px rgba(0, 0, 0, .25); }
.so::backdrop { background: rgba(0, 0, 0, .5); }
.so h2 { margin: 0 0 8px; font-size: 17px; overflow-wrap: anywhere; }
.so fieldset { border: none; margin: 0; padding: 0; }
.so-text { margin: 0 0 14px; font-size: var(--text-sm); color: var(--text-muted); }
.so-pick { display: flex; gap: 10px; align-items: flex-start; padding: 8px 0; cursor: pointer; }
.so-pick input { margin-top: 3px; }
.so-pick span { display: flex; flex-direction: column; gap: 2px; font-size: var(--text-sm); }
.so-pick small { color: var(--text-muted); font-size: 13px; }
.so-error { color: var(--status-bad); font-size: var(--text-sm); }
.so-buttons { display: flex; justify-content: flex-end; gap: 8px; margin-top: 18px; }
</style>
