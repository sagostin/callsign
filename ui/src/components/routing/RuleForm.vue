<template>
  <Teleport to="body">
    <div class="modal-overlay" @click.self="close">
      <form class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit routing rule' : 'New routing rule'" @submit.prevent="save">
        <div class="modal-header">
          <h3>{{ form.id ? 'Edit routing rule' : 'New routing rule' }}</h3>
          <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
        </div>
        <div class="modal-body">
          <p v-if="note" class="form-note">{{ note }}</p>
          <FormField label="Name" for="rr-name" required>
            <input id="rr-name" ref="nameInput" v-model="form.name" class="input-field" placeholder="e.g. Branch office">
          </FormField>
          <FormField label="Description" for="rr-desc" optional>
            <input id="rr-desc" v-model="form.description" class="input-field">
          </FormField>

          <FormField label="Match" for="rr-on" :hint="form.match_on === 'dialled'
            ? 'The digits as typed: 9 for an outside line, or a branch\'s short numbers.'
            : `What people dial becomes + and the country code first, so ${locale.example_dialled || 'a local number'} is matched as ${locale.example}.`">
            <select id="rr-on" v-model="form.match_on" class="input-field">
              <option value="e164">The number in international format</option>
              <option value="dialled">Exactly what was dialled</option>
            </select>
          </FormField>
          <div class="mode" role="radiogroup" aria-label="How to match">
            <label><input v-model="mode" type="radio" value="digits"> Prefix and length</label>
            <label><input v-model="mode" type="radio" value="pattern"> Pattern</label>
          </div>
          <div v-if="mode === 'digits'" class="row3">
            <FormField label="Starts with" for="rr-prefix" hint="Empty: any.">
              <input id="rr-prefix" v-model="form.digit_prefix" class="input-field code" inputmode="tel" :placeholder="form.match_on === 'dialled' ? '7' : '+44'">
            </FormField>
            <FormField label="Shortest" for="rr-min" hint="Digits, without the +.">
              <input id="rr-min" v-model.number="form.digit_min" type="number" min="1" max="20" class="input-field">
            </FormField>
            <FormField label="Longest" for="rr-max">
              <input id="rr-max" v-model.number="form.digit_max" type="number" min="1" max="20" class="input-field">
            </FormField>
          </div>
          <FormField v-else label="Pattern" for="rr-pattern" hint="A regular expression. The first (group) is what gets sent.">
            <input id="rr-pattern" v-model="form.dial_string" class="input-field code" placeholder="^7(\d{3})$">
          </FormField>

          <ListMatch v-model:list="form.number_list_id" v-model:not="form.not_on_list" v-model:trunks="form.list_trunks" :lists="lists" :can-pick-trunks="form.action === 'trunk'" />

          <FormField label="Only for extensions tagged" for="rr-tags" optional :hint="tagHint">
            <input id="rr-tags" v-model="form.tagsText" class="input-field" list="rr-tag-list" autocomplete="off" spellcheck="false" placeholder="sales, reception">
            <datalist id="rr-tag-list"><option v-for="t in tags" :key="t" :value="t" /></datalist>
          </FormField>
          <FormField v-if="tagList(form.tagsText).length && form.action !== 'refuse'" label="Everyone else" for="rr-others"
            >
            <select id="rr-others" v-model="others" class="input-field">
              <option value="next">Tries the next rule</option>
              <option value="refused">Is refused</option>
              <option value="code" :disabled="!asksCode">Enters a code</option>
            </select>
          </FormField>
          <FormField v-else-if="asksCode" label="Account code" for="rr-code"
            :hint="others === 'code' ? 'Faxes, broadcasts, callbacks and forwards can\'t enter one, so this rule refuses them.' : ''">
            <select id="rr-code" v-model="others" class="input-field">
              <option value="next">Not needed</option>
              <option value="code">Everyone enters one first</option>
            </select>
          </FormField>
          <CodeKind v-if="others === 'code' && asksCode && form.action !== 'refuse'" v-model:any="form.any_code" v-model:min="form.code_min" v-model:max="form.code_max"
            :right="tagList(form.tagsText).length ? 'One of your account codes with one of these tags' : 'One of your account codes'" />
          <div class="row2">
            <FormField label="When" for="rr-when" :hint="schedules.length ? '' : 'Add a time condition to limit a rule to certain hours.'">
              <select id="rr-when" v-model="when" class="input-field">
                <option value="always">Always</option>
                <option value="during" :disabled="!schedules.length">During a time condition</option>
                <option value="outside" :disabled="!schedules.length">Outside it, holidays included</option>
              </select>
            </FormField>
            <FormField v-if="when !== 'always'" label="Time condition" for="rr-tc" required>
              <select id="rr-tc" v-model.number="form.time_condition_id" class="input-field">
                <option :value="0" disabled>Pick one…</option>
                <option v-for="s in schedules" :key="s.id" :value="s.id">{{ s.name }}{{ s.enabled ? '' : ' (off)' }}</option>
              </select>
            </FormField>
          </div>

          <FormField label="Then" for="rr-action" :hint="actionHint">
            <select id="rr-action" v-model="form.action" class="input-field">
              <option value="trunk" :disabled="!trunks.length">Send it to a trunk</option>
              <option value="global" :disabled="!globals.length">Use one of the provider's routes</option>
              <option value="inside">Send it to something of yours</option>
              <option value="refuse">Refuse the call</option>
            </select>
          </FormField>
          <div v-if="form.action === 'trunk'" class="row2">
            <FormField label="Trunk" for="rr-gw" required>
              <select id="rr-gw" v-model.number="form.gateway_id" class="input-field">
                <option :value="0" disabled>Pick a trunk…</option>
                <option v-for="t in trunks" :key="t.id" :value="t.id">{{ t.name }}{{ t.enabled ? '' : ' (off)' }}</option>
              </select>
            </FormField>
            <FormField label="If it fails, try" for="rr-gw2" optional>
              <select id="rr-gw2" v-model.number="form.gateway_2_id" class="input-field">
                <option :value="0">No spare</option>
                <option v-for="t in trunks" :key="t.id" :value="t.id" :disabled="t.id === form.gateway_id">{{ t.name }}{{ t.enabled ? '' : ' (off)' }}</option>
              </select>
            </FormField>
          </div>
          <FormField v-if="form.action === 'global'" label="Provider's route" for="rr-global" required>
            <select id="rr-global" v-model.number="form.global_route_id" class="input-field">
              <option :value="0" disabled>Pick a route…</option>
              <option v-for="g in globals" :key="g.id" :value="g.id">{{ g.name }}{{ g.enabled ? '' : ' (off)' }}{{ g.needs_code ? ' (asks for a code)' : '' }}</option>
            </select>
          </FormField>
          <div v-if="form.action === 'inside'" class="dest">
            <span class="dest-label">Goes to</span>
            <DestinationPicker v-model:type="form.dest_type" v-model:target="form.dest_target" :allowed-types="INSIDE" label="Where the call goes" />
          </div>
          <template v-if="form.action === 'trunk' || form.action === 'global'">
            <div class="row2">
              <FormField label="Remove first digits" for="rr-strip" hint="The + counts as one.">
                <input id="rr-strip" v-model.number="form.strip_digits" type="number" min="0" class="input-field">
              </FormField>
              <FormField label="Add in front" for="rr-prepend">
                <input id="rr-prepend" v-model="form.prepend_digits" class="input-field code" inputmode="tel">
              </FormField>
            </div>
            <div class="row2">
              <FormField label="Caller ID to show" for="rr-cid" hint="A number picked with a feature code for one call still wins.">
                <select id="rr-cid" v-model="form.caller_id_number" class="input-field">
                  <option value="">The caller's usual one</option>
                  <option v-if="form.caller_id_number && !numbers.includes(form.caller_id_number)" :value="form.caller_id_number" disabled>{{ form.caller_id_number }} (no longer yours)</option>
                  <option v-for="n in numbers" :key="n" :value="n">{{ n }}</option>
                </select>
              </FormField>
              <FormField v-if="form.caller_id_number" label="Name to show" for="rr-cname" optional>
                <input id="rr-cname" v-model="form.caller_id_name" class="input-field" maxlength="64" autocomplete="off">
              </FormField>
            </div>
            <FormField label="Call class" for="rr-class" hint="Premium limits the rule to extensions allowed premium calls. The others are worked out from the number.">
              <select id="rr-class" v-model="form.toll_allow" class="input-field">
                <option value="">Work it out from the number</option>
                <option v-for="c in classes" :key="c" :value="c">{{ c }}</option>
              </select>
            </FormField>
          </template>
          <label class="checkbox-row"><input v-model="form.enabled" type="checkbox"> <span>Rule is on</span></label>
          <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn-secondary" @click="close">Cancel</button>
          <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save rule' }}</button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

<script setup>
// The form for one of a tenant's routing rules, new or being changed.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import CodeKind from '@/components/forms/CodeKind.vue'
import ListMatch from '@/components/forms/ListMatch.vue'
import DestinationPicker from '@/components/common/DestinationPicker.vue'
import { routingRulesAPI } from '@/services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const props = defineProps({
  rule: { type: Object, required: true }, // without an id it's a new one, and what it holds is filled in
  choices: { type: Object, required: true }, // choicesFrom(routingRulesAPI.list())
  note: { type: String, default: '' },
  prepare: { type: Function, default: null }, // runs with the rule before it's saved; throw to stop
})
const emit = defineEmits(['close', 'saved'])
const trunks = computed(() => props.choices.trunks)
const globals = computed(() => props.choices.globals)
const classes = computed(() => props.choices.classes)
const tags = computed(() => props.choices.tags)
const schedules = computed(() => props.choices.schedules)
const numbers = computed(() => props.choices.numbers)
const lists = computed(() => props.choices.lists)
const INSIDE = ['extension', 'ring_group', 'queue', 'ivr', 'time_condition', 'call_flow', 'conference', 'bridge', 'voicemail', 'fax_box']
const tagList = (text) => (text || '').split(',').map((t) => t.trim()).filter(Boolean)

const blank = () => ({
  name: '', description: '', match_on: 'e164', digit_prefix: '', digit_min: 7, digit_max: 15, dial_string: '',
  action: trunks.value.length ? 'trunk' : globals.value.length ? 'global' : 'refuse',
  gateway_id: trunks.value.length === 1 ? trunks.value[0].id : 0, gateway_2_id: 0, global_route_id: 0,
  strip_digits: 0, prepend_digits: '', toll_allow: '', enabled: true,
  tagsText: '', others_refused: false, time_condition_id: 0, caller_id_number: '', caller_id_name: '', dest_type: '', dest_target: '', number_list_id: 0, not_on_list: false, list_trunks: false,
  ...props.rule,
})
const existing = (r) => ({
  ...r, match_on: r.match_on || 'e164', action: r.action || 'trunk', gateway_2_id: r.gateway_2_id || 0, global_route_id: r.global_route_id || 0,
  tagsText: (r.tags || []).join(', '), time_condition_id: r.time_condition_id || 0, number_list_id: r.number_list_id === 0 ? -1 : r.number_list_id || 0, // 0: the list is gone
})
const form = ref(props.rule.id ? existing(props.rule) : blank())
const mode = ref(form.value.dial_string ? 'pattern' : 'digits')
const when = ref(!form.value.time_condition_id ? 'always' : form.value.outside_hours ? 'outside' : 'during')
const others = ref(form.value.needs_code ? 'code' : form.value.others_refused ? 'refused' : 'next') // what callers without the tags do
const saving = ref(false)
const formError = ref('')
const nameInput = ref(null)
const asksCode = computed(() => form.value.action === 'trunk' || form.value.action === 'global')

const actionHint = computed(() => ({
  trunk: 'Any number this rule matches can go out on the trunk.',
  global: "The call follows that route's own numbers, changes and restrictions. If the route doesn't take the number, the next rule is tried.",
  inside: "The call stays with you instead of going out. Faxes, broadcasts, callbacks and forwards skip this rule.",
  refuse: 'The caller hears that the call isn\'t allowed.',
}[form.value.action]))

const tagHint = computed(() => (tags.value.length ? `Commas between tags; any one will do. In use: ${tags.value.join(', ')}.` : 'Commas between tags; any one will do. Give tags to an extension, an extension profile or a class of service.'))

const close = () => { if (!saving.value) emit('close') }
const onKey = (e) => { if (e.key === 'Escape') close() }
onMounted(() => { nameInput.value?.focus(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

const save = async () => {
  const f = form.value
  const digits = mode.value === 'digits'
  saving.value = true
  formError.value = ''
  try {
    const data = {
      name: f.name, description: f.description, match_on: f.match_on, action: f.action, enabled: !!f.enabled, toll_allow: f.toll_allow,
      digit_prefix: digits ? f.digit_prefix : '', digit_min: Number(f.digit_min) || 0, digit_max: Number(f.digit_max) || 0,
      dial_string: digits ? '' : f.dial_string, strip_digits: Number(f.strip_digits) || 0, prepend_digits: f.prepend_digits,
      gateway_id: Number(f.gateway_id) || 0, gateway_2_id: Number(f.gateway_2_id) || null, global_route_id: Number(f.global_route_id) || null,
      tags: tagList(f.tagsText), others_refused: others.value === 'refused', needs_code: others.value === 'code' && asksCode.value,
      any_code: !!f.any_code, code_min: Number(f.code_min) || 0, code_max: Number(f.code_max) || 0,
      time_condition_id: when.value === 'always' ? null : Number(f.time_condition_id) || null, outside_hours: when.value === 'outside',
      number_list_id: f.number_list_id || null, not_on_list: !!f.not_on_list, list_trunks: !!f.list_trunks,
      caller_id_number: f.caller_id_number, caller_id_name: f.caller_id_name, dest_type: f.dest_type, dest_target: String(f.dest_target || ''),
    }
    if (f.number_list_id < 0) throw new Error('Pick a number list')
    if (when.value !== 'always' && !data.time_condition_id) throw new Error('Pick a time condition')
    if (!digits && !f.dial_string.trim()) throw new Error('Enter a pattern')
    await props.prepare?.(data)
    if (f.id) await routingRulesAPI.update(f.id, data)
    else await routingRulesAPI.create(data)
    emit('saved', data)
  } catch (e) {
    formError.value = e.data?.error || e.message || "The rule couldn't be saved"
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.btn-primary, .btn-secondary { display: inline-flex; align-items: center; gap: 6px; flex-shrink: 0; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: none; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: .5; cursor: not-allowed; }
.form-error { color: #b91c1c; font-size: 13px; }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field.code { font-family: ui-monospace, monospace; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.btn-close { background: none; border: none; font-size: 14px; cursor: pointer; color: var(--text-muted); }
.dest { display: flex; flex-direction: column; gap: 6px; }
.dest-label { font-size: 13px; font-weight: 500; }
.mode { display: flex; gap: 16px; font-size: 13px; }
.row2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.row3 { display: grid; grid-template-columns: 2fr 1fr 1fr; gap: 12px; }
.checkbox-row { display: flex; gap: 8px; align-items: center; font-size: 13px; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, .5); display: flex; align-items: center; justify-content: center; z-index: 2000; padding: 16px; }
.modal-card { background: #fff; border-radius: 8px; width: 620px; max-width: 100%; max-height: 90vh; overflow-y: auto; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 18px 22px 12px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; }
.modal-body { padding: 16px 22px; display: flex; flex-direction: column; gap: 12px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 22px; border-top: 1px solid var(--border-color); }
.form-note { margin: 0; padding: 10px 12px; border-radius: 6px; font-size: 13px; line-height: 1.5; background: #eff6ff; color: #1e3a8a; }
@media (max-width: 640px) { .row2, .row3 { grid-template-columns: 1fr; } }
</style>
