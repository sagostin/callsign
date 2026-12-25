<template>
  <section class="cq" aria-labelledby="cq-title">
    <div class="cq-head">
      <div>
        <h3 id="cq-title">Call quality</h3>
        <p class="cq-desc">
          From the audio the PBX received on each answered call: from the phone on calls out, from the carrier on calls in.
          Good is a MOS of {{ th.good.toFixed(1) }} or more, poor below {{ th.fair.toFixed(1) }}.
        </p>
      </div>
      <div class="cq-controls">
        <label class="cq-field">
          <span>Group by</span>
          <select v-model="by" class="input-field">
            <option value="day">Day</option>
            <option value="extension">Extension</option>
            <option value="gateway">Carrier</option>
            <option value="codec">Codec</option>
            <option value="remote_ip">Where the audio came from</option>
          </select>
        </label>
        <label class="cq-field">
          <span>Calls</span>
          <select v-model="direction" class="input-field">
            <option value="">All</option>
            <option value="outbound">Out</option>
            <option value="inbound">In</option>
            <option value="local">Internal</option>
          </select>
        </label>
        <button class="btn-secondary" type="button" @click="exportCsv">Export CSV</button>
      </div>
    </div>

    <p v-if="error" class="cq-error" role="alert">{{ error }}</p>
    <p v-else-if="loaded && !summary.calls" class="cq-empty">No measured calls in this period.</p>

    <template v-else-if="loaded">
      <div class="cq-kpis">
        <div class="cq-kpi">
          <span class="cq-kpi-label">Average MOS</span>
          <span class="cq-kpi-value" :class="mosClass(summary.avg_mos)">{{ summary.avg_mos.toFixed(2) }}</span>
          <span class="cq-kpi-sub">{{ summary.calls.toLocaleString() }} calls measured</span>
        </div>
        <div class="cq-kpi">
          <span class="cq-kpi-label">Poor calls</span>
          <span class="cq-kpi-value" :class="summary.poor_pct > 5 ? 'bad' : ''">{{ summary.poor_pct }}%</span>
          <span class="cq-kpi-sub">{{ summary.poor.toLocaleString() }} calls</span>
        </div>
        <div class="cq-kpi">
          <span class="cq-kpi-label">Packet loss</span>
          <span class="cq-kpi-value" :class="summary.loss_pct > 1 ? 'bad' : ''">{{ summary.loss_pct }}%</span>
          <span class="cq-kpi-sub">of audio packets</span>
        </div>
        <div class="cq-kpi">
          <span class="cq-kpi-label">Post-dial delay</span>
          <span class="cq-kpi-value">{{ summary.avg_pdd_ms ? `${(summary.avg_pdd_ms / 1000).toFixed(1)} s` : '—' }}</span>
          <span class="cq-kpi-sub">dialling to ringing, on average</span>
        </div>
      </div>

      <div class="cq-split" role="img" :aria-label="`${dist.good} good, ${dist.fair} fair, ${dist.poor} poor`">
        <span class="good" :style="{ flexGrow: dist.good }"></span>
        <span class="fair" :style="{ flexGrow: dist.fair }"></span>
        <span class="poor" :style="{ flexGrow: dist.poor }"></span>
      </div>
      <div class="cq-legend">
        <span><i class="dot good"></i>Good {{ dist.good }}</span>
        <span><i class="dot fair"></i>Fair {{ dist.fair }}</span>
        <span><i class="dot poor"></i>Poor {{ dist.poor }}</span>
      </div>

      <div class="cq-table-wrap">
        <table class="cq-table">
          <thead>
            <tr>
              <th>{{ groupLabel }}</th>
              <th class="num">Calls</th>
              <th class="num">Avg MOS</th>
              <th class="num">Worst</th>
              <th class="num">Poor</th>
              <th class="num">Loss</th>
              <th class="num">Post-dial delay</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.key">
              <td :class="{ mono: by === 'remote_ip' || by === 'extension' }">{{ r.key }}</td>
              <td class="num">{{ r.calls }}</td>
              <td class="num" :class="mosClass(r.avg_mos)">{{ r.avg_mos.toFixed(2) }}</td>
              <td class="num" :class="mosClass(r.min_mos)">{{ r.min_mos.toFixed(2) }}</td>
              <td class="num">{{ r.poor_pct }}%</td>
              <td class="num">{{ r.loss_pct }}%</td>
              <td class="num">{{ r.avg_pdd_ms ? `${(r.avg_pdd_ms / 1000).toFixed(1)} s` : '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <h4 v-if="worst.length" class="cq-sub">Worst calls</h4>
      <div v-if="worst.length" class="cq-table-wrap">
        <table class="cq-table">
          <thead>
            <tr>
              <th>When</th>
              <th>From</th>
              <th>To</th>
              <th>Extension</th>
              <th>Carrier</th>
              <th>Codec</th>
              <th>Audio from</th>
              <th class="num">MOS</th>
              <th class="num">Loss</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="w in worst" :key="w.id">
              <td>{{ new Date(w.start_time).toLocaleString() }}</td>
              <td class="mono">{{ w.caller_id_number }}</td>
              <td class="mono">{{ w.destination_number }}</td>
              <td class="mono">{{ w.extension || '—' }}</td>
              <td>{{ w.gateway_name || '—' }}</td>
              <td>{{ w.codec || '—' }}</td>
              <td class="mono">{{ w.remote_media_ip || '—' }}</td>
              <td class="num bad">{{ w.mos.toFixed(2) }}</td>
              <td class="num">{{ w.loss_pct }}%</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { reportsAPI } from '@/services/api'

const props = defineProps({ start: { type: String, default: '' }, end: { type: String, default: '' } })

const by = ref('day')
const direction = ref('')
const loaded = ref(false)
const error = ref('')
const summary = ref({})
const dist = ref({ good: 0, fair: 0, poor: 0 })
const rows = ref([])
const worst = ref([])
const th = ref({ good: 4.0, fair: 3.6 })

const groupLabel = computed(() => ({ day: 'Date', extension: 'Extension', gateway: 'Carrier', codec: 'Codec', remote_ip: 'Audio from' })[by.value])

const params = () => ({ start: props.start, end: props.end, by: by.value, ...(direction.value ? { direction: direction.value } : {}) })

async function load() {
  if (!props.start || !props.end) return
  error.value = ''
  try {
    const res = await reportsAPI.callQuality(params())
    const d = res.data || {}
    summary.value = d.summary || {}
    dist.value = d.distribution || { good: 0, fair: 0, poor: 0 }
    rows.value = d.rows || []
    worst.value = d.worst || []
    if (d.thresholds) th.value = d.thresholds
    loaded.value = true
  } catch (e) {
    error.value = e.message || "Couldn't load call quality"
  }
}
watch(() => [props.start, props.end, by.value, direction.value], load, { immediate: true })

function mosClass(m) {
  if (!m) return ''
  if (m >= th.value.good) return 'good'
  if (m >= th.value.fair) return 'fair'
  return 'bad'
}

async function exportCsv() {
  try {
    const res = await reportsAPI.export({ type: 'call-quality', ...params() })
    const url = URL.createObjectURL(new Blob([res.data], { type: 'text/csv' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `call-quality-${by.value}-${props.start}-to-${props.end}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch (e) {
    error.value = e.message || "Couldn't export"
  }
}
</script>

<style scoped>
.cq { margin-top: 24px; background: var(--bg-card, #fff); border: 1px solid var(--border-color, #e2e8f0); border-radius: 10px; padding: 20px; }
.cq-head { display: flex; justify-content: space-between; gap: 16px; flex-wrap: wrap; margin-bottom: 16px; }
.cq-head h3 { margin: 0 0 4px; }
.cq-desc { margin: 0; font-size: 13px; color: var(--text-muted, #64748b); max-width: 62ch; }
.cq-controls { display: flex; gap: 10px; align-items: flex-end; flex-wrap: wrap; }
.cq-field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--text-muted, #64748b); }
.cq-error { color: var(--status-bad, #dc2626); font-size: 13px; }
.cq-empty { color: var(--text-muted, #64748b); font-size: 13px; }
.cq-kpis { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-bottom: 16px; }
.cq-kpi { display: flex; flex-direction: column; gap: 2px; padding: 12px; border: 1px solid var(--border-color, #e2e8f0); border-radius: 8px; }
.cq-kpi-label { font-size: 12px; color: var(--text-muted, #64748b); }
.cq-kpi-value { font-size: 22px; font-weight: 600; font-variant-numeric: tabular-nums; }
.cq-kpi-sub { font-size: 11px; color: var(--text-muted, #64748b); }
.cq-split { display: flex; height: 10px; border-radius: 5px; overflow: hidden; background: var(--bg-subtle, #f1f5f9); }
.cq-split span { flex-basis: 0; }
.cq-split .good, .dot.good { background: #16a34a; }
.cq-split .fair, .dot.fair { background: #d97706; }
.cq-split .poor, .dot.poor { background: #dc2626; }
.cq-legend { display: flex; gap: 16px; font-size: 12px; color: var(--text-muted, #64748b); margin: 6px 0 16px; }
.dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; margin-right: 6px; }
.cq-table-wrap { overflow-x: auto; }
.cq-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.cq-table th { text-align: left; font-weight: 500; color: var(--text-muted, #64748b); padding: 6px 8px; border-bottom: 1px solid var(--border-color, #e2e8f0); white-space: nowrap; }
.cq-table td { padding: 6px 8px; border-bottom: 1px solid var(--border-color, #f1f5f9); }
.cq-table .num { text-align: right; font-variant-numeric: tabular-nums; }
.cq-table .mono { font-family: var(--font-mono, monospace); }
.cq-sub { margin: 20px 0 8px; font-size: 14px; }
.good { color: #16a34a; }
.fair { color: #b45309; }
.bad { color: #dc2626; }
@media (max-width: 760px) { .cq-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
