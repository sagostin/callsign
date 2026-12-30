<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Reports</h2>
      <p class="text-muted text-sm">
        Calls, who made and took them, queues and call quality.<template v-if="zone"> Days and hours are in {{ zone.replace(/_/g, ' ') }} time.</template>
      </p>
    </div>
    <div class="date-filter">
      <button
        v-for="p in presets"
        :key="p.days"
        type="button"
        class="filter-btn"
        :class="{ active: days === p.days }"
        :aria-pressed="days === p.days"
        @click="setDays(p.days)"
      >{{ p.label }}</button>
      <button class="btn-primary" type="button" @click="exportCsv">Export CSV</button>
    </div>
  </div>

  <div v-if="!days" class="custom-range">
    <label>
      From
      <input type="date" v-model="customStart" :max="customEnd" @change="fetchData" />
    </label>
    <label>
      To
      <input type="date" v-model="customEnd" :min="customStart" @change="fetchData" />
    </label>
  </div>
  <p v-if="error" class="load-error" role="alert">{{ error }}</p>

  <div class="kpi-grid">
    <div class="kpi-card">
      <div class="kpi-label">Total Calls</div>
      <div class="kpi-value">{{ kpis.totalCalls }}</div>
    </div>
    <div class="kpi-card">
      <div class="kpi-label">Avg Handle Time</div>
      <div class="kpi-value">{{ kpis.avgHandle }}</div>
    </div>
    <div class="kpi-card">
      <div class="kpi-label">Missed Calls</div>
      <div class="kpi-value">{{ kpis.missed }}</div>
      <div class="kpi-trend bad" v-if="kpis.missedPct">{{ kpis.missedPct }}</div>
    </div>
    <div class="kpi-card">
      <div class="kpi-label">Answer Rate</div>
      <div class="kpi-value">{{ kpis.answerRate }}</div>
    </div>
  </div>

  <div class="charts-section">
    <div class="chart-container main">
      <h3>Call Volume ({{ { hour: 'Hourly', day: 'Daily', week: 'Weekly' }[interval] }})</h3>
      <div class="chart-wrapper">
        <Bar v-if="donutTotal > 0" :data="barChartData" :options="barChartOptions" />
        <div v-else class="chart-empty">No calls in this period</div>
      </div>
    </div>

    <div class="chart-container side">
      <h3>Disposition</h3>
      <div class="chart-wrapper donut-wrapper">
        <Doughnut v-if="donutTotal > 0" :data="donutChartData" :options="donutChartOptions" />
        <div v-else class="chart-empty">No calls in this period</div>
        <div v-if="donutTotal > 0" class="donut-center">
          <span class="total">{{ donutTotal }}</span>
          <span class="label">Calls</span>
        </div>
      </div>
      <div class="legend">
        <div class="item">
          <span class="dot color-1"></span>Answered ({{ dispositions.answered }})
        </div>
        <div class="item">
          <span class="dot color-2"></span>Missed ({{ dispositions.missed }})
        </div>
      </div>
    </div>
  </div>

  <UsageReport :start="range.start" :end="range.end" />
  <QueueReport :start="range.start" :end="range.end" />
  <CallQuality :start="range.start" :end="range.end" />
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { Bar, Doughnut } from 'vue-chartjs'
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  BarElement,
  ArcElement,
  Title,
  Tooltip,
  Legend,
} from 'chart.js'
import { reportsAPI } from '../../services/api'
import UsageReport from '@/components/reports/UsageReport.vue'
import QueueReport from '@/components/reports/QueueReport.vue'
import CallQuality from '@/components/reports/CallQuality.vue'

ChartJS.register(CategoryScale, LinearScale, BarElement, ArcElement, Title, Tooltip, Legend)

const kpis = reactive({ totalCalls: '—', avgHandle: '—', missed: '—', missedPct: '', answerRate: '—' })

const presets = [
  { days: 1, label: 'Today' },
  { days: 7, label: 'Last 7 days' },
  { days: 30, label: 'Last 30 days' },
  { days: 0, label: 'Custom' },
]
const days = ref(7) // 0: the dates below
const customStart = ref('')
const customEnd = ref('')

const volumeRows = ref([])
const interval = ref('hour')
const dispositions = reactive({ answered: 0, missed: 0 })
const zone = ref('')
const error = ref('')

// The period every section shows, as the server worked it out: today is the
// company's, wherever the browser is.
const range = reactive({ start: '', end: '' })

// Periods come on the company's clock ("2026-12-30T14:00"), so they're
// written as they are, not moved to the browser's time zone.
function periodLabel(period) {
  const [day, time] = period.split('T')
  const at = new Date(`${day}T${time || '00:00'}Z`)
  const date = at.toLocaleDateString(undefined, { month: 'short', day: 'numeric', timeZone: 'UTC' })
  if (!time) return date
  const hour = at.toLocaleTimeString(undefined, { hour: 'numeric', timeZone: 'UTC' })
  return range.start === range.end ? hour : `${date}, ${hour}`
}

const barChartData = computed(() => {
  const labels = volumeRows.value.map((r) => periodLabel(r.period))
  const data = volumeRows.value.map((r) => r.total_calls ?? 0)
  return {
    labels,
    datasets: [
      {
        label: 'Total Calls',
        data,
        backgroundColor: '#3b82f6',
        borderRadius: 4,
        barPercentage: 0.7,
        categoryPercentage: 0.8,
      },
    ],
  }
})

const barChartOptions = {
  responsive: true,
  maintainAspectRatio: false,
  plugins: {
    legend: { display: false },
    tooltip: {
      backgroundColor: '#0f172a',
      titleColor: '#f8fafc',
      bodyColor: '#f8fafc',
      padding: 10,
      cornerRadius: 6,
      callbacks: {
        title: (items) => items[0]?.label || '',
        label: (item) => `${item.raw} call${item.raw === 1 ? '' : 's'}`,
      },
    },
  },
  scales: {
    y: {
      beginAtZero: true,
      grid: { color: '#f1f5f9' },
      ticks: { color: '#94a3b8', font: { size: 10 }, precision: 0 },
      border: { display: false },
    },
    x: {
      grid: { display: false },
      ticks: {
        color: '#94a3b8',
        font: { size: 10 },
        maxTicksLimit: 12,
      },
      border: { display: false },
    },
  },
}

const donutTotal = computed(() => {
  return volumeRows.value.reduce((sum, r) => sum + (r.total_calls ?? 0), 0)
})

const donutChartData = computed(() => {
  const answered = volumeRows.value.reduce((sum, r) => sum + (r.answered ?? 0), 0)
  const missed = volumeRows.value.reduce((sum, r) => sum + (r.missed ?? 0), 0)
  return {
    labels: ['Answered', 'Missed'],
    datasets: [
      {
        data: [answered, missed],
        backgroundColor: ['#3b82f6', '#ef4444'],
        borderWidth: 0,
        hoverOffset: 4,
      },
    ],
  }
})

const donutChartOptions = {
  responsive: true,
  maintainAspectRatio: false,
  cutout: '70%',
  plugins: {
    legend: { display: false },
    tooltip: {
      backgroundColor: '#0f172a',
      titleColor: '#f8fafc',
      bodyColor: '#f8fafc',
      padding: 10,
      cornerRadius: 6,
      callbacks: {
        label: (item) => `${item.label}: ${item.raw}`,
      },
    },
  },
}

function setDays(n) {
  if (!n) {
    customStart.value = range.start
    customEnd.value = range.end
  }
  days.value = n
  fetchData()
}

const dayCount = () => (Date.parse(customEnd.value) - Date.parse(customStart.value)) / 86400000 + 1

let asked = 0
async function fetchData() {
  if (!days.value && !(dayCount() > 0)) return // a date is missing, or they're the wrong way round
  const n = days.value || dayCount()
  const params = days.value ? { last: days.value } : { start: customStart.value, end: customEnd.value }
  const mine = ++asked
  try {
    const [vol, totals] = await Promise.all([
      reportsAPI.callVolume({ ...params, interval: n <= 7 ? 'hour' : n <= 120 ? 'day' : 'week' }),
      reportsAPI.kpi(params),
    ])
    if (mine !== asked) return
    error.value = ''
    range.start = vol._meta.start
    range.end = vol._meta.end
    zone.value = vol._meta.time_zone
    interval.value = vol._meta.interval
    volumeRows.value = vol.data

    const kpi = totals.data
    const total = kpi.total_calls
    kpis.totalCalls = total.toLocaleString()
    const acd = Math.round(kpi.acd_seconds)
    kpis.avgHandle = acd > 60 ? `${Math.floor(acd / 60)}m ${acd % 60}s` : `${acd}s`
    kpis.missed = kpi.missed_calls.toLocaleString()
    kpis.missedPct = total ? `${Math.round((kpi.missed_calls / total) * 100)}% of total` : ''
    kpis.answerRate = total ? `${Math.round((kpi.answered_calls / total) * 100)}%` : '—'
    dispositions.answered = kpi.answered_calls
    dispositions.missed = kpi.missed_calls
  } catch (err) {
    if (mine === asked) error.value = err.message || "Couldn't load the reports"
  }
}

onMounted(fetchData)

async function exportCsv() {
  try {
    const { start, end } = range
    const res = await reportsAPI.export({ type: 'call-volume', start, end })
    const url = URL.createObjectURL(new Blob([res.data], { type: 'text/csv' }))
    const link = document.createElement('a')
    link.href = url
    link.download = `report-${start}-to-${end}.csv`
    link.click()
    URL.revokeObjectURL(url)
  } catch (err) {
    error.value = err.message || "Couldn't export"
  }
}
</script>

<style scoped>
.view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: var(--spacing-md);
  margin-bottom: var(--spacing-lg);
}

.date-filter {
  flex-shrink: 0;
  max-width: 100%;
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.filter-btn {
  background: white;
  border: 1px solid var(--border-color);
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--text-main);
  cursor: pointer;
  transition: all var(--transition-fast);
}

.filter-btn:hover {
  border-color: var(--border-hover);
  background: var(--bg-hover);
}

.filter-btn.active {
  background: var(--primary-subtle);
  border-color: var(--primary-color);
  color: var(--primary-text);
}

.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-weight: 500;
  font-size: var(--text-sm);
  cursor: pointer;
  transition: background var(--transition-fast);
}

.btn-primary:hover {
  background-color: var(--primary-hover);
}

.custom-range {
  display: flex;
  gap: 16px;
  margin-bottom: var(--spacing-lg);
  align-items: center;
}

.custom-range label {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-sm);
  color: var(--text-main);
  font-weight: 500;
}

.custom-range input[type='date'] {
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  padding: 6px 10px;
  font-size: var(--text-sm);
  color: var(--text-main);
  font-family: inherit;
}

.load-error {
  color: var(--status-bad);
  font-size: var(--text-sm);
  margin-bottom: var(--spacing-md);
}

/* KPIs */
.kpi-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: var(--spacing-lg);
  margin-bottom: var(--spacing-xl);
}

.kpi-card {
  background: white;
  padding: var(--spacing-lg);
  border-radius: var(--radius-md);
  border: 1px solid var(--border-color);
  box-shadow: var(--shadow-sm);
}

.kpi-label {
  font-size: 11px;
  text-transform: uppercase;
  color: var(--text-muted);
  font-weight: 700;
  margin-bottom: 4px;
}
.kpi-value {
  font-size: 28px;
  font-weight: 700;
  color: var(--text-primary);
  margin-bottom: 4px;
}
.kpi-trend {
  font-size: 11px;
  font-weight: 600;
}
.kpi-trend.bad {
  color: var(--status-bad);
}

/* CHARTS */
.charts-section {
  display: grid;
  grid-template-columns: 2fr 1fr;
  gap: var(--spacing-lg);
}

.chart-container {
  background: white;
  padding: var(--spacing-lg);
  border-radius: var(--radius-md);
  border: 1px solid var(--border-color);
  box-shadow: var(--shadow-sm);
}

.chart-container h3 {
  font-size: 16px;
  font-weight: 600;
  margin-bottom: 24px;
}

.chart-wrapper {
  height: 240px;
  position: relative;
}

.chart-empty {
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--text-muted);
  font-size: var(--text-sm);
}

.donut-wrapper {
  display: flex;
  align-items: center;
  justify-content: center;
}

.donut-center {
  position: absolute;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}

.total {
  font-size: 20px;
  font-weight: 700;
  color: var(--text-primary);
}
.label {
  font-size: 10px;
  color: var(--text-muted);
  text-transform: uppercase;
}

.legend .item {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-sm);
  margin-bottom: 8px;
}

.dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
}
.color-1 {
  background: var(--primary-color);
}
.color-2 {
  background: #ef4444;
}

@media (max-width: 1024px) {
  .charts-section {
    grid-template-columns: 1fr;
  }
  .kpi-grid {
    grid-template-columns: repeat(2, 1fr);
  }
}

@media (max-width: 900px) {
  .kpi-grid {
    grid-template-columns: 1fr;
  }
  .view-header {
    flex-direction: column;
    align-items: flex-start;
    gap: var(--spacing-md);
  }
}
</style>
