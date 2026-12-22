<template>
  <div class="tdiff">
    <div class="tdiff-toolbar">
      <div class="seg" role="tablist" aria-label="Compare">
        <button
          v-for="opt in availableModes" :key="opt.value"
          type="button" role="tab"
          :aria-selected="against === opt.value"
          :class="{ active: against === opt.value }"
          @click="against = opt.value"
        >{{ opt.label }}</button>
      </div>
      <div class="tdiff-controls">
        <label class="ctl">
          Context
          <select v-model.number="context">
            <option :value="3">3 lines</option>
            <option :value="10">10 lines</option>
            <option :value="-1">Whole file</option>
          </select>
        </label>
        <div class="seg small" aria-label="Layout">
          <button type="button" :class="{ active: layout === 'unified' }" @click="layout = 'unified'">Unified</button>
          <button type="button" :class="{ active: layout === 'split' }" @click="layout = 'split'">Side by side</button>
        </div>
        <button type="button" class="link-btn" :disabled="!diff || diff.identical" @click="downloadPatch">Download .diff</button>
      </div>
    </div>

    <p class="tdiff-help">{{ modeHelp }}</p>

    <div v-if="source" class="tdiff-source">
      <span>From <a :href="sourceLink" target="_blank" rel="noopener noreferrer">FusionPBX</a>
        <code>{{ source.upstream_paths.join(', ') }}</code>
        at <code>{{ source.upstream_commit.slice(0, 12) }}</code> ({{ source.license }})</span>
      <span>Seed version {{ source.version }}<template v-if="source.template_version && source.template_version < source.version">, this copy is from v{{ source.template_version }}</template></span>
      <ul v-if="against === 'upstream' && source.fixups.length" class="fixups">
        <li v-for="f in source.fixups" :key="f">Fixed before conversion: {{ f }}</li>
      </ul>
    </div>

    <div v-if="loading" class="tdiff-state">Comparing…</div>
    <div v-else-if="error" class="tdiff-state bad">{{ error }}</div>
    <template v-else-if="diff">
      <div class="tdiff-summary">
        <span v-if="diff.identical">No differences.</span>
        <template v-else>
          <span class="add">+{{ diff.added }}</span>
          <span class="del">−{{ diff.removed }}</span>
          <span class="muted">{{ diff.old_name }} → {{ diff.new_name }}</span>
        </template>
      </div>

      <div v-if="!diff.identical" class="tdiff-body" :class="layout">
        <template v-for="(h, hi) in diff.hunks" :key="hi">
          <div class="hunk-head">@@ −{{ h.old_start }},{{ h.old_lines }} +{{ h.new_start }},{{ h.new_lines }} @@</div>

          <table v-if="layout === 'unified'" class="lines">
            <tbody>
              <tr v-for="(l, li) in h.lines" :key="li" :class="l.kind">
                <td class="num">{{ l.old || '' }}</td>
                <td class="num">{{ l.new || '' }}</td>
                <td class="sign">{{ l.kind === 'add' ? '+' : l.kind === 'del' ? '−' : '' }}</td>
                <td class="code">{{ l.text }}</td>
              </tr>
            </tbody>
          </table>

          <table v-else class="lines split">
            <tbody>
              <tr v-for="(row, ri) in splitRows(h)" :key="ri">
                <td class="num">{{ row.left?.old || '' }}</td>
                <td class="code" :class="row.left ? row.left.kind : 'empty'">{{ row.left?.text ?? '' }}</td>
                <td class="num">{{ row.right?.new || '' }}</td>
                <td class="code" :class="row.right ? row.right.kind : 'empty'">{{ row.right?.text ?? '' }}</td>
              </tr>
            </tbody>
          </table>
        </template>
      </div>
    </template>
  </div>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { deviceTemplatesAPI } from '@/services/api'

const props = defineProps({
  templateId: { type: [Number, String], required: true },
  hasSource: { type: Boolean, default: false }, // template came from a seed
  hasParent: { type: Boolean, default: false }, // template is a copy
  isOriginal: { type: Boolean, default: false }, // the seeded system template itself
  // Bump to refetch (e.g. after saving)
  version: { type: Number, default: 0 },
})

const modes = [
  { value: 'original', label: 'Changes from original', needs: 'source' },
  { value: 'parent', label: 'Changes from copied template', needs: 'parent' },
  { value: 'upstream', label: 'FusionPBX source → CallSign', needs: 'source' },
]
const availableModes = computed(() => modes.filter(m =>
  (m.needs === 'source' && props.hasSource) || (m.needs === 'parent' && props.hasParent)))

const against = ref(availableModes.value[0]?.value || 'original')
const context = ref(3)
const layout = ref('unified')
const loading = ref(false)
const error = ref('')
const diff = ref(null)
const source = ref(null)

const modeHelp = computed(() => {
  switch (against.value) {
    case 'original':
      return props.isOriginal
        ? 'Edits made to this seeded template since it was imported.'
        : 'What this template changes compared to the seeded original it came from.'
    case 'parent':
      return 'What this template changes compared to the template it was copied from.'
    case 'upstream':
      return 'How the FusionPBX file was converted: Smarty tags on the left, CallSign template syntax on the right.'
    default:
      return ''
  }
})

const sourceLink = computed(() => {
  if (!source.value) return '#'
  const path = source.value.upstream_paths[source.value.upstream_paths.length - 1]
  return `${source.value.upstream_repo}/blob/${source.value.upstream_commit}/resources/templates/provision/${path}`
})

async function load() {
  if (!availableModes.value.length) return
  loading.value = true
  error.value = ''
  try {
    const res = await deviceTemplatesAPI.diff(props.templateId, against.value, context.value)
    diff.value = res.data.diff
    source.value = res.data.source || null
  } catch (e) {
    diff.value = null
    error.value = e.message || 'Could not load the comparison'
  } finally {
    loading.value = false
  }
}

watch([against, context, () => props.templateId, () => props.version], load, { immediate: true })

// Pair deleted and added runs so changed lines sit next to each other.
function splitRows(h) {
  const rows = []
  let dels = []
  let adds = []
  const flush = () => {
    const n = Math.max(dels.length, adds.length)
    for (let i = 0; i < n; i++) rows.push({ left: dels[i], right: adds[i] })
    dels = []
    adds = []
  }
  for (const l of h.lines) {
    if (l.kind === 'del') dels.push(l)
    else if (l.kind === 'add') adds.push(l)
    else {
      flush()
      rows.push({ left: l, right: l })
    }
  }
  flush()
  return rows
}

function downloadPatch() {
  if (!diff.value?.unified) return
  const blob = new Blob([diff.value.unified], { type: 'text/x-diff' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `template-${props.templateId}-${against.value}.diff`
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}
</script>

<style scoped>
.tdiff { display: flex; flex-direction: column; gap: 12px; min-height: 0; }
.tdiff-toolbar { display: flex; flex-wrap: wrap; gap: 12px; justify-content: space-between; align-items: center; }
.tdiff-controls { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }

.seg { display: inline-flex; background: var(--bg-app); border: 1px solid var(--border-color); border-radius: var(--radius-sm); padding: 2px; }
.seg button {
  border: none; background: none; padding: 6px 12px; font-size: 13px; font-weight: 500;
  color: var(--text-muted); border-radius: calc(var(--radius-sm) - 2px); cursor: pointer;
}
.seg button.active { background: var(--bg-card); color: var(--text-primary); box-shadow: var(--shadow-sm); }
.seg button:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 1px; }
.seg.small button { padding: 4px 10px; font-size: 12px; }

.ctl { display: inline-flex; gap: 6px; align-items: center; font-size: 12px; color: var(--text-muted); }
.ctl select { padding: 4px 6px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 12px; background: var(--bg-card); }

.link-btn { background: none; border: none; color: var(--primary-color); font-size: 12px; cursor: pointer; padding: 0; }
.link-btn:disabled { color: var(--text-muted); cursor: default; }

.tdiff-help { margin: 0; font-size: 13px; color: var(--text-secondary); }
.tdiff-source { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-muted); }
.tdiff-source code { font-size: 11px; background: var(--bg-app); padding: 1px 4px; border-radius: 3px; }
.fixups { margin: 4px 0 0; padding-left: 18px; color: var(--status-warn); }

.tdiff-state { padding: 24px; text-align: center; color: var(--text-muted); font-size: 13px; }
.tdiff-state.bad { color: var(--status-bad); }

.tdiff-summary { display: flex; gap: 10px; align-items: baseline; font-size: 13px; }
.tdiff-summary .add { color: var(--status-good); font-weight: 600; }
.tdiff-summary .del { color: var(--status-bad); font-weight: 600; }
.tdiff-summary .muted { color: var(--text-muted); font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.tdiff-body { border: 1px solid var(--border-color); border-radius: var(--radius-sm); overflow: auto; max-height: 65vh; background: var(--bg-card); }
.hunk-head {
  position: sticky; left: 0; background: var(--status-info-subtle); color: var(--status-info);
  font-family: 'Fira Code', ui-monospace, monospace; font-size: 12px; padding: 4px 10px;
  border-top: 1px solid var(--border-color);
}
.hunk-head:first-child { border-top: none; }

.lines { border-collapse: collapse; width: 100%; font-family: 'Fira Code', ui-monospace, monospace; font-size: 12px; line-height: 1.5; }
.lines td { padding: 0 8px; vertical-align: top; }
.lines .num { width: 1%; min-width: 44px; text-align: right; color: var(--text-placeholder); user-select: none; border-right: 1px solid var(--border-color); white-space: nowrap; }
.lines .sign { width: 1%; color: var(--text-muted); user-select: none; }
.lines .code { white-space: pre; tab-size: 4; }
.lines tr.add, .lines td.code.add { background: var(--status-good-subtle); }
.lines tr.del, .lines td.code.del { background: var(--status-bad-subtle); }
.lines tr.add .sign { color: var(--status-good); }
.lines tr.del .sign { color: var(--status-bad); }
.lines.split { table-layout: fixed; }
.lines.split .num { width: 52px; }
.lines.split .code { width: calc(50% - 52px); overflow: hidden; text-overflow: ellipsis; }
.lines.split td.code.empty { background: var(--bg-app); }
</style>
