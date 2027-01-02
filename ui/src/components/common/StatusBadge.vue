<template>
  <span class="badge" :class="badgeClass">
    <span v-if="showDot" class="status-dot" aria-hidden="true"></span>{{ current.label }}
  </span>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  status: {
    type: String,
    default: 'unknown'
  },
  type: { // success, warning, error or neutral; else it goes by the status
    type: String,
    default: ''
  },
  showDot: {
    type: Boolean,
    default: false
  }
})

// Status normalization and display mapping
const statusMap = {
  // Active/Positive states
  'active': { label: 'Active', type: 'success' },
  'online': { label: 'Online', type: 'success' },
  'enabled': { label: 'Enabled', type: 'success' },
  'completed': { label: 'Completed', type: 'success' },
  'success': { label: 'Success', type: 'success' },
  'good': { label: 'Good', type: 'success' },
  'healthy': { label: 'Healthy', type: 'success' },
  'idle': { label: 'Idle', type: 'success' },
  'available': { label: 'Available', type: 'success' },
  'registered': { label: 'Registered', type: 'success' },
  
  // Warning states
  'warning': { label: 'Warning', type: 'warning' },
  'warn': { label: 'Warning', type: 'warning' },
  'pending': { label: 'Pending', type: 'warning' },
  'processing': { label: 'Processing', type: 'warning' },
  'in_progress': { label: 'In progress', type: 'warning' },
  'in call': { label: 'In call', type: 'warning' },
  'ringing': { label: 'Ringing', type: 'warning' },
  'busy': { label: 'Busy', type: 'warning' },
  'onhold': { label: 'On hold', type: 'warning' },
  'dnd': { label: 'DND', type: 'warning' },
  'away': { label: 'Away', type: 'warning' },
  'engaged': { label: 'Busy', type: 'warning' },
  'running': { label: 'Running', type: 'warning' },
  'scheduled': { label: 'Scheduled', type: 'warning' },
  'paused': { label: 'Paused', type: 'neutral' },
  
  // Error/Negative states
  'error': { label: 'Error', type: 'error' },
  'failed': { label: 'Failed', type: 'error' },
    'suspended': { label: 'Suspended', type: 'error' },
  
  // Neutral states: off is a choice, not a fault
  'inactive': { label: 'Inactive', type: 'neutral' },
  'offline': { label: 'Offline', type: 'neutral' },
  'disabled': { label: 'Disabled', type: 'neutral' },
  'unregistered': { label: 'Unregistered', type: 'neutral' },
  'unknown': { label: 'Unknown', type: 'neutral' },
  'neutral': { label: 'Neutral', type: 'neutral' },
  'draft': { label: 'Draft', type: 'neutral' }
}

// A status not listed here shows as it is, in sentence case.
const current = computed(() => {
  const key = props.status?.toString().toLowerCase().trim()
  if (statusMap[key]) return statusMap[key]
  const text = (props.status || 'unknown').toString().replace(/_/g, ' ')
  return { label: text.charAt(0).toUpperCase() + text.slice(1), type: 'neutral' }
})

const looks = { success: 'badge-good', warning: 'badge-warn', error: 'badge-bad', neutral: 'badge-neutral' }
const badgeClass = computed(() => looks[props.type || current.value.type] || 'badge-neutral')
</script>

<style scoped>
.status-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; flex-shrink: 0; }
</style>
