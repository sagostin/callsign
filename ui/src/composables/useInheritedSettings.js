// One scope's inherited settings, for <InheritedSettings>. Changes are kept
// here until submit(), so they save with their form's button.
// load() returns the API response; save(module, key, value, locked) sets
// or clears one value and returns the scope's refreshed list.
import { computed, ref } from 'vue'

const listOf = (res) => (Array.isArray(res) ? res : Array.isArray(res?.data) ? res.data : [])
export const settingId = (s) => `${s.module}.${s.key}`
const none = (v) => v === null || v === undefined

export function useInheritedSettings(load, save, toast) {
  const stored = ref([])
  const drafts = ref({}) // "module.key" → { value, locked }
  const loading = ref(false)
  const busy = ref(false)

  // As they will be once saved.
  const settings = computed(() => stored.value.map((s) => {
    const d = drafts.value[settingId(s)]
    if (!d) return s
    const own = none(d.value) ? null : d.value
    return {
      ...s, own, own_locked: d.locked, changed: true, problem: problemOf(s, own),
      value: own ?? s.inherited,
      source: own === null ? s.inherited_source : 'own',
      source_name: undefined,
    }
  }))
  const changed = computed(() => settings.value.filter((s) => s.changed))
  const dirty = computed(() => changed.value.length > 0)
  const problems = computed(() => changed.value.filter((s) => s.problem).length)

  function set(s, value, locked) {
    const id = settingId(s)
    const was = stored.value.find((x) => settingId(x) === id)
    const next = { ...drafts.value }
    const lock = !none(value) && !!locked
    if ((none(value) && none(was?.own)) || (value === was?.own && lock === !!was?.own_locked)) delete next[id]
    else next[id] = { value: none(value) ? null : value, locked: lock }
    drafts.value = next
  }
  const undo = () => { drafts.value = {} }
  const drop = (id) => {
    const next = { ...drafts.value }
    delete next[id]
    drafts.value = next
  }

  // Throws nothing: the settings shown stay as they were.
  async function refresh() {
    loading.value = true
    try {
      stored.value = listOf(await load())
    } catch (e) {
      toast?.error?.(e.message || 'Failed to load settings')
    } finally {
      loading.value = false
    }
  }
  const clear = () => { stored.value = []; undo() }

  // { "module.key": value } of what changed, for a page that saves them
  // together with its other fields. Follow with undo() and refresh().
  const changes = () => Object.fromEntries(changed.value.map((s) => [settingId(s), tidy(s.own)]))

  // Saves what changed, one by one. What is saved stays saved if a later one
  // is refused; that one and the rest stay unsaved. Throws the refusal.
  async function submit() {
    busy.value = true
    try {
      for (const s of changed.value) {
        let res
        try {
          res = await save(s.module, s.key, tidy(s.own), s.own_locked)
        } catch (e) {
          throw new Error(`${s.label}: ${e.data?.error || e.message || "it couldn't be saved"}`)
        }
        stored.value = listOf(res)
        drop(settingId(s))
      }
    } finally {
      busy.value = false
    }
  }

  return { settings, loading, busy, dirty, problems, refresh, clear, set, undo, drop, changes, submit }
}

const tidy = (v) => (typeof v === 'string' ? v.trim() : v)

function problemOf(s, own) {
  if (own === null) return ''
  if (s.type === 'phone_number') return own !== '' && !own.trim() ? 'Enter a number.' : ''
  if (typeof own === 'number') {
    if (!Number.isInteger(own)) return 'Use a whole number.'
    if ((s.min !== undefined && own < s.min) || (s.max !== undefined && own > s.max)) return `Use ${s.min} to ${s.max}.`
  }
  return ''
}
