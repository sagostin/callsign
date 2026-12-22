<template>
  <div class="view-header">
    <div class="header-left">
      <button class="back-link" @click="$router.push('/admin/routing')">← Back to Routing</button>
      <h2>Add New Number</h2>
    </div>
  </div>

  <div class="form-container">
    <div class="form-section">
      <h3>1. Number Details</h3>
      <div class="form-grid">
        <div class="form-group">
          <label>Phone Number</label>
          <input 
            type="text" 
            v-model="form.destinationNumber" 
            class="input-field" 
            placeholder="+14155550101"
          >
        </div>

        <div class="form-group">
          <label>Description (optional)</label>
          <input 
            type="text" 
            v-model="form.description" 
            class="input-field" 
            placeholder="Main line, Support, etc."
          >
        </div>
      </div>
    </div>

    <div class="form-section" v-if="form.destinationNumber">
      <h3>2. Initial Routing</h3>
      <div class="form-group">
        <label>Send Calls To</label>
        <DestinationPicker
          v-model:type="form.destinationType"
          v-model:target="form.destinationTarget"
          label="Initial routing"
        />
      </div>
    </div>

    <div class="form-actions">
      <button 
        class="btn-primary large" 
        :disabled="!isValid || isSaving" 
        @click="saveNumber"
      >
        <span v-if="isSaving">Creating...</span>
        <span v-else>Create Number</span>
      </button>
    </div>

    <div v-if="errorMessage" class="error-message">
      {{ errorMessage }}
    </div>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { useRouter } from 'vue-router'
import { numbersAPI } from '@/services/api'
import DestinationPicker from '@/components/common/DestinationPicker.vue'
import { useDestinations } from '@/services/destinations'

const router = useRouter()
const { findType } = useDestinations()

const form = ref({
  destinationNumber: '',
  description: '',
  destinationType: 'extension',
  destinationTarget: ''
})

const isSaving = ref(false)
const errorMessage = ref('')

// A target is needed unless the type takes none (hang up).
const isValid = computed(() => {
  if (!form.value.destinationNumber?.trim() || !form.value.destinationType) return false
  return findType(form.value.destinationType)?.target === 'none' || !!form.value.destinationTarget
})

const saveNumber = async () => {
  if (!isValid.value || isSaving.value) return

  isSaving.value = true
  errorMessage.value = ''

  try {
    const payload = {
      destination_number: form.value.destinationNumber.trim(),
      description: form.value.description.trim(),
      destination_type: form.value.destinationType,
      destination_target: form.value.destinationTarget,
      enabled: true
    }

    await numbersAPI.create(payload)
    router.push('/admin/routing')
  } catch (err) {
    errorMessage.value = err.message || 'Failed to create number. Please try again.'
  } finally {
    isSaving.value = false
  }
}
</script>

<style scoped>
.header-left {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: var(--spacing-xl);
}

.back-link {
  background: none;
  border: none;
  color: var(--text-muted);
  cursor: pointer;
  padding: 0;
  font-size: var(--text-xs);
  text-align: left;
}
.back-link:hover { text-decoration: underline; color: var(--primary-color); }

.form-container {
  max-width: 600px;
  display: flex;
  flex-direction: column;
  gap: var(--spacing-xl);
}

.form-section h3 {
  font-size: var(--text-md);
  color: var(--text-primary);
  font-weight: 600;
  margin-bottom: var(--spacing-md);
  border-bottom: 1px solid var(--border-color);
  padding-bottom: 8px;
}

.form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--spacing-md);
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

label {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
  letter-spacing: 0.05em;
}

.input-field {
  padding: 10px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  color: var(--text-primary);
  outline: none;
  background: white;
  transition: border-color var(--transition-fast);
}

.input-field:focus {
  border-color: var(--primary-color);
}

.input-group {
  display: flex;
  gap: 8px;
}
.input-group .input-field { flex: 1; }

.number-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(120px, 1fr));
  gap: var(--spacing-sm);
}

.number-card {
  padding: 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  text-align: center;
  font-size: var(--text-sm);
  cursor: pointer;
  background: white;
  transition: all var(--transition-fast);
}

.number-card:hover {
  border-color: var(--primary-color);
}

.number-card.selected {
  background-color: var(--primary-light);
  border-color: var(--primary-color);
  color: var(--primary-color);
  font-weight: 600;
}

.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 12px 24px;
  border-radius: var(--radius-sm);
  font-weight: 600;
  cursor: pointer;
  width: 100%;
}
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }

.btn-secondary {
  background: white;
  border: 1px solid var(--border-color);
  padding: 0 16px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--text-main);
  cursor: pointer;
}

.error-message {
  color: var(--error-color, #dc3545);
  padding: 12px;
  background: var(--error-bg, #f8d7da);
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  margin-top: var(--spacing-md);
}
</style>
