<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Time Conditions</h2>
        <p>Send calls one way during the scheduled hours and another way outside them.</p>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" @click="showHolidayModal = true">
        <CalendarIcon class="btn-icon-left" />
        Holidays
      </button>
      <button class="btn-primary" @click="$router.push('/admin/time-conditions/new')">+ New Time Condition</button>
    </div>
  </div>


  <!-- Tabs -->
  <div class="tabs">
    <button class="tab" :class="{ active: activeTab === 'conditions' }" @click="activeTab = 'conditions'">Time Conditions</button>
    <button class="tab" :class="{ active: activeTab === 'holidays' }" @click="activeTab = 'holidays'">Holiday Lists</button>
  </div>

  <!-- TIME CONDITIONS TAB -->
  <div class="tab-content" v-if="activeTab === 'conditions'">
    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input aria-label="Search time conditions" type="text" v-model="searchQuery" placeholder="Search time conditions..." class="search-input">
      </div>
      <select aria-label="Status" v-model="filterStatus" class="filter-select">
        <option value="">All Statuses</option>
        <option value="active">In hours now</option>
        <option value="inactive">Outside hours now</option>
      </select>
    </div>

    <div class="conditions-list">
      <div class="condition-card" v-for="tc in filteredConditions" :key="tc.id" :class="{ active: tc.currentMatch }">
        <div class="condition-header">
          <div class="condition-info">
            <h4>{{ tc.name }}</h4>
            <div class="condition-meta">
              <span>Ext. {{ tc.extension }}</span>
              <span v-if="tc.enabled" class="badge" :class="tc.currentMatch ? 'badge-good' : 'badge-neutral'">{{ tc.currentMatch ? 'In hours now' : 'Outside hours now' }}</span>
            </div>
          </div>
          <label class="switch">
            <input type="checkbox" v-model="tc.enabled" :aria-label="`${tc.name} is on`" @change="toggleCondition(tc)">
            <span class="slider round"></span>
          </label>
        </div>

        <div class="condition-schedule">
          <div class="schedule-visual">
            <div class="day-column" v-for="day in ['Mon','Tue','Wed','Thu','Fri','Sat','Sun']" :key="day">
              <span class="day-label">{{ day }}</span>
              <div class="day-bar">
                <div 
                  v-for="(rule, ri) in getRulesForDay(tc, day)" 
                  :key="ri" 
                  class="time-block"
                  :style="getTimeBlockStyle(rule)"
                  :title="`${rule.startTime} - ${rule.endTime}`"
                ></div>
              </div>
            </div>
          </div>
        </div>

        <div class="condition-destinations">
          <div class="dest-row match">
            <span class="dest-label">In hours</span>
            <span class="dest-target">{{ formatDestination(tc.matchDestType, tc.matchDestValue) }}</span>
          </div>
          <div class="dest-row nomatch">
            <span class="dest-label">Outside hours</span>
            <span class="dest-target">{{ formatDestination(tc.noMatchDestType, tc.noMatchDestValue) }}</span>
          </div>
        </div>

        <div class="condition-actions">
          <button class="btn-link" @click="$router.push(`/admin/time-conditions/${tc.id}`)">Edit</button>
          <button class="btn-link" @click="duplicateCondition(tc)">Duplicate</button>
          <button class="btn-link text-bad" @click="deleteCondition(tc)">Delete</button>
        </div>
      </div>
    </div>
  </div>

  <!-- HOLIDAYS TAB -->
  <div class="tab-content" v-else-if="activeTab === 'holidays'">
    <div class="holidays-header">
      <p class="text-muted">On these dates a time condition counts as outside hours.</p>
      <button class="btn-primary" @click="showHolidayModal = true">+ New Holiday List</button>
    </div>

    <div class="holidays-grid">
      <div class="holiday-card" v-for="list in holidayLists" :key="list.id">
        <div class="holiday-header">
                    <div class="holiday-info">
            <h4>{{ list.name }}</h4>
            <span class="holiday-meta">{{ list.count === 1 ? '1 date' : `${list.count} dates` }}</span>
          </div>
          <span class="source-badge">{{ list.source }}</span>
        </div>
        
        <div class="holiday-preview">
          <div class="preview-date" v-for="date in list.upcoming" :key="date.date">
            <span class="date-label">{{ date.name }}</span>
            <span class="date-value">{{ date.date }}</span>
          </div>
        </div>
        
        <div class="holiday-actions">
          <button class="btn-link" @click="editHolidayList(list)">Edit</button>
          <button class="btn-link" @click="syncHolidayList(list)" v-if="list.source === 'External URL'">
            <RefreshCwIcon class="btn-icon-sm" /> Sync
          </button>
          <button class="btn-link text-bad" @click="deleteHolidayList(list)">Delete</button>
        </div>
      </div>
    </div>
  </div>

  <!-- Holiday Modal -->
  <div v-if="showHolidayModal" class="modal-overlay" @click.self="showHolidayModal = false">
    <div class="modal-card">
      <div class="modal-header">
        <h3>{{ editingHoliday ? 'Edit Holiday List' : 'New Holiday List' }}</h3>
        <button aria-label="Close" class="btn-icon" @click="showHolidayModal = false"><XIcon class="icon-sm" /></button>
      </div>
      
      <div class="modal-body">
        <div class="form-group">
          <label for="time-conditions-list-name">List Name</label>
          <input id="time-conditions-list-name" v-model="holidayForm.name" class="input-field" placeholder="e.g. Public holidays">
        </div>

        <div class="form-group">
          <label>Source</label>
          <div class="source-toggle">
            <button class="toggle-btn" :class="{ active: holidayForm.source === 'manual' }" @click="holidayForm.source = 'manual'">Manual Entry</button>
            <button class="toggle-btn" :class="{ active: holidayForm.source === 'url' }" @click="holidayForm.source = 'url'">External URL</button>
          </div>
        </div>

        <div v-if="holidayForm.source === 'url'" class="form-group">
          <label for="time-conditions-ics-url">ICS/URL</label>
          <input id="time-conditions-ics-url" v-model="holidayForm.url" class="input-field" placeholder="https://example.com/holidays.ics">
          <span class="help-text">Supports iCal (.ics) format</span>
        </div>

        <div v-else class="dates-editor">
          <div class="date-row" v-for="(date, i) in holidayForm.dates" :key="i">
            <input type="date" v-model="date.date" class="input-field">
            <input type="text" v-model="date.name" class="input-field flex-1" placeholder="Holiday name">
            <button :aria-label="`Remove date ${i + 1}`" class="btn-icon" @click="removeHolidayDate(i)"><XIcon class="icon-sm" /></button>
          </div>
          <button class="btn-secondary small" @click="addHolidayDate">+ Add Date</button>
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showHolidayModal = false">Cancel</button>
        <button class="btn-primary" @click="saveHolidayList" :disabled="!holidayForm.name">Save List</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
import { Calendar as CalendarIcon, Search as SearchIcon, RefreshCw as RefreshCwIcon, X as XIcon } from 'lucide-vue-next'
import { timeConditionsAPI, holidaysAPI } from '@/services/api'
import { useDestinations } from '@/services/destinations'

const { describeDestination, usedByText, refresh: refreshDestinations } = useDestinations()

const toast = inject('toast')
const activeTab = ref('conditions')
const searchQuery = ref('')
const filterStatus = ref('')

// Time Conditions Data
const timeConditions = ref([])
const isLoading = ref(false)

onMounted(async () => {
  await Promise.all([fetchTimeConditions(), fetchHolidayLists()])
})

async function fetchTimeConditions() {
  isLoading.value = true
  try {
    const response = await timeConditionsAPI.list()
    const rawData = response.data || []
    timeConditions.value = rawData.map(tc => {
      // Convert backend model to UI format
      const schedule = buildSchedule(tc)
      return {
        id: tc.id,
        name: tc.name,
        extension: tc.extension || '',
        enabled: tc.enabled !== false,
        timezone: tc.timezone || 'UTC',
        currentMatch: isCurrentlyMatching(schedule, tc.timezone),
        rules: schedule,
        matchDestType: tc.match_dest_type,
        matchDestValue: tc.match_dest_value,
        noMatchDestType: tc.nomatch_dest_type,
        noMatchDestValue: tc.nomatch_dest_value
      }
    })
  } catch (error) {
    console.error('Failed to load time conditions', error)
    toast?.error(error.message, 'Failed to load time conditions')
  } finally {
    isLoading.value = false
  }
}

function buildSchedule(tc) {
  // Convert weekdays array (0=Sun, 1=Mon, etc.) to day names
  const dayNames = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
  const days = (tc.weekdays || []).map(d => dayNames[d]).filter(Boolean)
  
  if (days.length === 0 || !tc.start_time || !tc.end_time) {
    return []
  }
  
  return [{
    days,
    startTime: tc.start_time,
    endTime: tc.end_time
  }]
}

// "Queue 8000 · Support" from the server's destination list.
function formatDestination(type, value) {
  if (!type || type === 'continue') return 'Continue'
  return describeDestination(type, value)
}

function isCurrentlyMatching(rules, timezone) {
  if (!rules || rules.length === 0) return false
  
  const now = new Date()
  // Simple timezone handling - for proper timezone support use a library
  const currentDay = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'][now.getDay()]
  const currentHour = now.getHours()
  const currentMin = now.getMinutes()
  const currentTime = currentHour * 60 + currentMin

  return rules.some(rule => {
    if (!rule.days?.includes(currentDay)) return false
    const startParts = (rule.startTime || '00:00').split(':')
    const endParts = (rule.endTime || '23:59').split(':')
    const startMins = parseInt(startParts[0]) * 60 + parseInt(startParts[1] || 0)
    const endMins = parseInt(endParts[0]) * 60 + parseInt(endParts[1] || 0)
    return currentTime >= startMins && currentTime <= endMins
  })
}




const filteredConditions = computed(() => {
  return timeConditions.value.filter(tc => {
    const matchesSearch = tc.name.toLowerCase().includes(searchQuery.value.toLowerCase())
    const matchesStatus = !filterStatus.value || 
      (filterStatus.value === 'active' && tc.currentMatch) ||
      (filterStatus.value === 'inactive' && !tc.currentMatch)
    return matchesSearch && matchesStatus
  })
})

const getRulesForDay = (tc, day) => {
  return tc.rules.filter(r => r.days.includes(day))
}

const getTimeBlockStyle = (rule) => {
  const start = parseInt(rule.startTime.split(':')[0])
  const end = parseInt(rule.endTime.split(':')[0])
  const left = (start / 24) * 100
  const width = ((end - start) / 24) * 100
  return { left: `${left}%`, width: `${width}%` }
}

const toggleCondition = async (tc) => {
  try {
    await timeConditionsAPI.update(tc.id, { enabled: tc.enabled })
    toast?.success(`Time condition ${tc.enabled ? 'enabled' : 'disabled'}`)
  } catch (error) {
    tc.enabled = !tc.enabled
    toast?.error(error.message, 'Failed to update time condition')
  }
}

const duplicateCondition = async (tc) => {
  try {
    const copy = {
      name: `${tc.name} (Copy)`,
      enabled: false,
      // Copy other fields as needed
    }
    await timeConditionsAPI.create(copy)
    await fetchTimeConditions()
    toast?.success('Time condition duplicated')
  } catch (error) {
    toast?.error(error.message, 'Failed to duplicate time condition')
  }
}

const deleteCondition = async (tc) => {
  const usage = await usedByText('time_condition', tc.extension || tc.id)
  if (!(await askFirst(`Delete "${tc.name}"?${usage ? `\n\n${usage}` : ''}`, 'Delete'))) return
  try {
    await timeConditionsAPI.delete(tc.id)
    timeConditions.value = timeConditions.value.filter(t => t.id !== tc.id)
    refreshDestinations()
    toast?.success('Time condition deleted')
  } catch (error) {
    toast?.error(error.message, 'Failed to delete time condition')
  }
}

// Holiday Lists
const holidayLists = ref([])

async function fetchHolidayLists() {
  try {
    const response = await holidaysAPI.list()
    holidayLists.value = (response.data || []).map(list => ({
      id: list.id,
      name: list.name,
      count: list.dates?.length || list.count || 0,
      source: list.external_url ? 'External URL' : 'Manual',
      url: list.external_url,
      dates: list.dates || [],
      upcoming: getUpcomingDates(list.dates || [])
    }))
  } catch (error) {
    console.error('Failed to load holiday lists', error)
    holidayLists.value = []
  }
}

function getUpcomingDates(dates) {
  const now = new Date()
  now.setHours(0, 0, 0, 0)
  // "2027-01-01" alone is midnight UTC, the day before west of Greenwich
  return dates
    .map(d => ({ ...d, dateObj: new Date(`${String(d.date).slice(0, 10)}T00:00:00`) }))
    .filter(d => d.dateObj >= now)
    .sort((a, b) => a.dateObj - b.dateObj)
    .slice(0, 3)
    .map(d => ({
      name: d.name,
      date: d.dateObj.toLocaleDateString([], { month: 'short', day: 'numeric' })
    }))
}

const showHolidayModal = ref(false)
const editingHoliday = ref(null)
const holidayForm = ref({
  name: '',
  source: 'manual',
  url: '',
  dates: [{ date: '', name: '' }]
})

const addHolidayDate = () => {
  holidayForm.value.dates.push({ date: '', name: '' })
}

const removeHolidayDate = (i) => {
  holidayForm.value.dates.splice(i, 1)
}

const editHolidayList = (list) => {
  editingHoliday.value = list
  holidayForm.value = {
    name: list.name,
    source: list.source === 'External URL' ? 'url' : 'manual',
    url: list.url || '',
    dates: list.dates?.length ? list.dates : [{ date: '', name: '' }]
  }
  showHolidayModal.value = true
}

const syncHolidayList = async (list) => {
  try {
    await holidaysAPI.sync(list.id)
    await fetchHolidayLists()
    toast?.success(`Synced ${list.name}`)
  } catch (error) {
    toast?.error(error.message, 'Failed to sync holiday list')
  }
}

const saveHolidayList = async () => {
  try {
    const payload = {
      name: holidayForm.value.name,
      external_url: holidayForm.value.source === 'url' ? holidayForm.value.url : null,
      dates: holidayForm.value.source === 'manual' ? holidayForm.value.dates.filter(d => d.date) : []
    }
    
    if (editingHoliday.value) {
      await holidaysAPI.update(editingHoliday.value.id, payload)
      toast?.success('Holiday list updated')
    } else {
      await holidaysAPI.create(payload)
      toast?.success('Holiday list created')
    }
    await fetchHolidayLists()
    closeHolidayModal()
  } catch (error) {
    toast?.error(error.message, 'Failed to save holiday list')
  }
}

const deleteHolidayList = async (list) => {
  if (!(await askFirst(`Delete "${list.name}"?`, 'Delete'))) return
  try {
    await holidaysAPI.delete(list.id)
    holidayLists.value = holidayLists.value.filter(l => l.id !== list.id)
    toast?.success('Holiday list deleted')
  } catch (error) {
    toast?.error(error.message, 'Failed to delete holiday list')
  }
}

const closeHolidayModal = () => {
  showHolidayModal.value = false
  editingHoliday.value = null
  holidayForm.value = { name: '', source: 'manual', url: '', dates: [{ date: '', name: '' }] }
}
</script>

<style scoped>
.form-group { margin-bottom: 16px; }
/* Stats Row */

/* Tabs */

/* Filter Bar */
.search-input { width: 100%; }

/* Conditions List */
.conditions-list { display: flex; flex-direction: column; gap: 16px; }
.condition-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; transition: var(--transition-colors); }

.condition-header { display: flex; align-items: center; gap: 12px; margin-bottom: 16px; }

.condition-info { flex: 1; }
.condition-info h4 { font-size: 15px; font-weight: 600; margin: 0; }
.condition-meta { display: flex; align-items: center; gap: 8px; margin-top: 2px; font-size: 13px; color: var(--text-secondary); }

/* Visual Schedule */
.schedule-visual { display: flex; gap: 4px; margin-bottom: 16px; }
.day-column { flex: 1; display: flex; flex-direction: column; gap: 4px; }
.day-label { font-size: 12px; text-align: center; color: var(--text-muted); }
.day-bar { height: 20px; background: #e2e8f0; border-radius: 2px; position: relative; overflow: hidden; }
.time-block { position: absolute; top: 2px; bottom: 2px; background: var(--primary-color); border-radius: 2px; min-width: 4px; }

/* Destinations */
.condition-destinations { display: flex; gap: 16px; margin-bottom: 12px; }
.dest-row { display: flex; align-items: center; gap: 6px; font-size: 13px; flex: 1; flex-wrap: wrap; }
.dest-label { font-weight: 500; color: var(--text-muted); font-size: 13px; }
.dest-target { color: var(--text-main); font-weight: 500; }

.condition-actions { display: flex; gap: 12px; justify-content: flex-end; padding-top: 12px; border-top: 1px solid var(--border-color); }

/* Holidays */
.holidays-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; }
.holidays-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 16px; }
.holiday-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; }

.holiday-header { display: flex; align-items: center; gap: 12px; margin-bottom: 12px; }
.holiday-info { flex: 1; }
.holiday-info h4 { font-size: 14px; font-weight: 600; margin: 0; }
.holiday-meta { font-size: 11px; color: var(--text-muted); }
.source-badge { font-size: 10px; background: #f3f4f6; color: #6b7280; padding: 2px 8px; border-radius: 99px; font-weight: 600; }

.holiday-preview { display: flex; flex-direction: column; gap: 4px; margin-bottom: 12px; }
.preview-date { display: flex; justify-content: space-between; padding: 4px 8px; background: var(--bg-app); border-radius: 4px; font-size: 12px; }
.date-label { font-weight: 500; }
.date-value { color: var(--text-muted); }

.holiday-actions { display: flex; gap: 12px; justify-content: flex-end; padding-top: 12px; border-top: 1px solid var(--border-color); }

/* Buttons */
.icon-sm { width: 16px; height: 16px; }
.icon-md { width: 20px; height: 20px; }
.text-bad { color: var(--status-bad); }

/* Switch */
.switch { position: relative; display: inline-block; width: 36px; height: 20px; }
.switch input { opacity: 0; width: 0; height: 0; }
.slider { position: absolute; cursor: pointer; top: 0; left: 0; right: 0; bottom: 0; background-color: var(--border-color); transition: .3s; }
.slider:before { position: absolute; content: ""; height: 14px; width: 14px; left: 3px; bottom: 3px; background-color: white; transition: .3s; }
input:checked + .slider { background-color: var(--primary-color); }
input:checked + .slider:before { transform: translateX(16px); }
.slider.round { border-radius: 20px; }
.slider.round:before { border-radius: 50%; }

/* Modal */
.modal-card { width: 100%; max-width: 500px; display: flex; flex-direction: column; }
label { font-size: 13px; font-weight: 500; color: var(--text-primary); }
.flex-1 { flex: 1; }

.source-toggle { display: flex; gap: 4px; background: var(--bg-app); padding: 4px; border-radius: var(--radius-sm); }
.toggle-btn { flex: 1; padding: 8px; border: none; background: transparent; border-radius: 4px; font-size: 13px; font-weight: 500; cursor: pointer; color: var(--text-muted); }
.toggle-btn.active { background: white; color: var(--primary-color); box-shadow: var(--shadow-sm); }

.dates-editor { display: flex; flex-direction: column; gap: 8px; }
.date-row { display: flex; gap: 8px; align-items: center; }
</style>
