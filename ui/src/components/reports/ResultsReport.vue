<template>
  <!-- Nothing to say to a company that doesn't use results -->
  <section v-if="error || used" class="cq" aria-labelledby="rr-title">
    <div class="cq-head">
      <h3 id="rr-title">By result</h3>
      <button class="btn-secondary" type="button" @click="exportCsv">Export CSV</button>
    </div>
    <p v-if="error" class="cq-error" role="alert">{{ error }}</p>
    <div v-if="used" class="cq-table-wrap">
      <table v-stack class="cq-table">
        <thead><tr><th>Result</th><th class="num">Calls</th><th class="num">Talk time</th></tr></thead>
        <tbody>
          <tr v-for="r in rows" :key="r.result">
            <td>
              <router-link v-if="r.result" :to="{ path: '/admin/cdr', query: { result: r.result, start, end } }" title="See the calls">{{ r.result }}</router-link>
              <template v-else>No result</template>
            </td>
            <td class="num">{{ r.calls.toLocaleString() }}</td>
            <td class="num">{{ time(r.talk_sec) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { reportsAPI } from '@/services/api'

const props = defineProps({ start: { type: String, default: '' }, end: { type: String, default: '' } })
const rows = ref([])
const error = ref('')
const used = computed(() => rows.value.some((r) => r.result))

let asked = 0
watch(() => [props.start, props.end], async () => {
  if (!props.start || !props.end) return
  const mine = ++asked
  try {
    const { data } = await reportsAPI.callResults({ start: props.start, end: props.end })
    if (mine !== asked) return
    error.value = ''
    // Calls without a result come last, however many there are.
    rows.value = [...data.filter((r) => r.result), ...data.filter((r) => !r.result)]
  } catch (e) {
    if (mine === asked) error.value = e.message || "Couldn't load the report"
  }
}, { immediate: true })

function time(sec) {
  if (sec < 60) return `${sec} s`
  const m = Math.round(sec / 60)
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${m % 60} min`
}

async function exportCsv() {
  try {
    const res = await reportsAPI.export({ type: 'call-results', start: props.start, end: props.end })
    const url = URL.createObjectURL(new Blob([res.data], { type: 'text/csv' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `call-results-${props.start}-to-${props.end}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch (e) {
    error.value = e.message || "Couldn't export"
  }
}
</script>

<style scoped src="./report.css"></style>
