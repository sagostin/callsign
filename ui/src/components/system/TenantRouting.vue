<template>
  <FormSection title="Call routing"
    :description="`What this tenant's own routing rules may use. Its calls already use your carrier routes; this adds choices for its admins to pick in their rules. ${rules ? `It has ${rules} ${rules === 1 ? 'rule' : 'rules'} now. ` : ''}Taking one away stops the rules that use it. Changes save as you make them and apply from the next call.`">

    <p v-if="loadError" class="tr-error" role="alert">{{ loadError }} <button type="button" class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <template v-else>
      <fieldset>
        <legend>Trunks</legend>
        <p class="text-muted text-sm">The tenant can send any number to a trunk you allow, with its own changes to the digits. Your carrier routes' restrictions don't apply there.</p>
        <p v-if="!trunks.length" class="text-sm">There are no trunks yet.</p>
        <label v-for="t in trunks" :key="t.id" class="tr-check">
          <input v-model="picked.trunks" type="checkbox" :value="t.id" :disabled="t.owned || saving" @change="save" />
          <span>{{ t.name }}<span class="text-muted">{{ t.owned ? ' (belongs to this tenant)' : '' }}{{ t.enabled ? '' : ' (off)' }}</span></span>
        </label>
      </fieldset>
      <fieldset>
        <legend>Numbers</legend>
        <p class="text-muted text-sm">You give the tenant its numbers under <router-link to="/system/numbers">Numbers</router-link>. Its admins choose where they ring.</p>
        <label class="tr-check">
          <input v-model="addNumbers" type="checkbox" :disabled="saving" @change="save" />
          <span>Its admins may also add and remove numbers on your trunks themselves</span>
        </label>
      </fieldset>
      <fieldset>
        <legend>Trunks of its own</legend>
        <p class="text-muted text-sm">Its admins can connect carriers themselves. Such a trunk carries only this tenant's calls: its admins add the numbers that arrive on it, and incoming calls reach just this tenant's numbers. Emergency calls stay on your routes. At 0, the ones it added stop working.</p>
        <label class="tr-own">Up to <input v-model.number="ownTrunks" type="number" min="0" :max="maxOwn" :disabled="saving" @change="save" /> trunks<span class="text-muted">{{ added ? ` (it has ${added})` : '' }}</span></label>
      </fieldset>
      <fieldset>
        <legend>Carrier routes</legend>
        <p class="text-muted text-sm">The tenant can send calls to a route by name. The route keeps its own numbers, changes and call class.</p>
        <p v-if="!routes.length" class="text-sm">There are no carrier routes yet.</p>
        <label v-for="r in routes" :key="r.id" class="tr-check">
          <input v-model="picked.routes" type="checkbox" :value="r.id" :disabled="saving" @change="save" />
          <span>{{ r.name }}<span class="text-muted">{{ r.only_picked ? ' (only when picked)' : '' }}{{ r.enabled ? '' : ' (off)' }}</span></span>
        </label>
      </fieldset>
      <fieldset v-if="lists.length">
        <legend>Number lists</legend>
        <p class="text-muted text-sm">The tenant's rules can match numbers on a list of yours. It sees the list's name, not the numbers.</p>
        <label v-for="l in lists" :key="l.id" class="tr-check">
          <input v-model="picked.lists" type="checkbox" :value="l.id" :disabled="saving" @change="save" />
          <span>{{ l.name }}<span class="text-muted">{{ l.enabled ? '' : ' (empty)' }}</span></span>
        </label>
      </fieldset>
      <p v-if="saveError" class="tr-error" role="alert">{{ saveError }}</p>
    </template>
  </FormSection>
</template>

<script setup>
import { ref, inject, onMounted } from 'vue'
import FormSection from '@/components/forms/FormSection.vue'
import { systemAPI } from '@/services/api'

const props = defineProps({ tenantId: { type: [String, Number], required: true } })
const toast = inject('toast', null)
const trunks = ref([])
const routes = ref([])
const lists = ref([])
const rules = ref(0)
const ownTrunks = ref(0)
const maxOwn = ref(50)
const added = ref(0)
const addNumbers = ref(false)
const picked = ref({ trunks: [], routes: [], lists: [] })
const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const saveError = ref('')

const show = (res) => {
  const d = res.data
  trunks.value = d.trunks || []
  routes.value = d.global_routes || []
  lists.value = d.lists || []
  rules.value = d.rules || 0
  ownTrunks.value = d.own_trunks || 0
  maxOwn.value = d.max_own_trunks || 50
  added.value = d.trunks_added || 0
  addNumbers.value = !!d.add_numbers
  const ids = (list) => list.filter((x) => x.allowed).map((x) => x.id)
  picked.value = { trunks: ids(trunks.value), routes: ids(routes.value), lists: ids(lists.value) }
}
const load = async () => {
  try {
    show(await systemAPI.getTenantRouting(props.tenantId))
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The trunks and routes couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)

const save = async () => {
  saving.value = true
  saveError.value = ''
  try {
    const owned = new Set(trunks.value.filter((t) => t.owned).map((t) => t.id))
    show(await systemAPI.setTenantRouting(props.tenantId, {
      trunks: picked.value.trunks.filter((id) => !owned.has(id)),
      global_routes: picked.value.routes,
      lists: picked.value.lists,
      own_trunks: Number(ownTrunks.value) || 0,
      add_numbers: addNumbers.value,
    }))
    toast?.success('Call routing saved')
  } catch (e) {
    saveError.value = e.data?.error || e.message || "The change couldn't be saved"
    await load()
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
fieldset { border: 1px solid var(--border-color); border-radius: 8px; padding: 12px 16px 14px; margin: 0; min-width: 0; }
legend { font-size: 14px; font-weight: 600; padding: 0 6px; }
fieldset p { margin: 0 0 8px; max-width: 72ch; }
.tr-check { display: flex; align-items: center; gap: 8px; padding: 5px 0; font-size: 14px; }
.tr-own { font-size: 14px; }
.tr-own input { width: 64px; margin: 0 4px; padding: 5px 8px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; }
.tr-error { color: #b91c1c; font-size: 13px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 13px; cursor: pointer; }
</style>
