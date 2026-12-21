<template>
  <div class="view-header">
    <div class="header-left">
      <button class="back-link" @click="$router.push('/admin/queues')">← Back to Queues</button>
      <h2>{{ isNew ? 'Add New Queue' : 'Edit Queue' }}</h2>
    </div>
  </div>

  <div class="form-container">
    <div class="form-section">
      <h3>1. Queue Details</h3>
      <div class="form-group">
        <label>Queue Name</label>
        <input type="text" v-model="form.name" class="input-field" placeholder="Sales Main">
      </div>

      <div class="form-group">
        <label>Extension Number</label>
        <input type="text" v-model="form.extension" class="input-field" placeholder="8000">
      </div>

      <div class="form-group">
        <label>Strategy</label>
        <select v-model="form.strategy" class="input-field">
          <option v-for="s in strategies" :key="s.value" :value="s.value">{{ s.label }}</option>
        </select>
        <span class="help-text">{{ strategies.find(s => s.value === form.strategy)?.hint }}</span>
      </div>

      <div class="form-group">
        <label class="checkbox-label">
          <input type="checkbox" v-model="form.enabled" />
          Enabled
        </label>
      </div>
    </div>

    <div class="form-section">
      <h3>2. Agents</h3>
      <div class="agent-selection">
        <div class="form-group">
          <label>Add Agents</label>
          <div class="input-group">
            <select v-model="selectedAgent" class="input-field">
              <option value="" disabled>Select extension...</option>
              <option v-for="ext in unassignedExtensions" :key="ext.id" :value="ext.id">
                {{ ext.extension }} - {{ ext.name || 'Extension' }}
              </option>
            </select>
            <button class="btn-secondary" @click="addAgent">Add</button>
          </div>
        </div>

        <div class="agent-list" v-if="form.agents.length > 0 || otherAgents.length > 0">
          <div class="list-header">
             <span class="col-agent">Agent</span>
             <span class="col-tier">Tier</span>
             <span class="col-actions">Order</span>
          </div>
          <div v-for="(agent, index) in form.agents" :key="agent.extension_id" class="agent-row">
            <span class="agent-name">{{ agentLabel(agent) }}</span>
            <select v-model.number="agent.tier_level" class="input-field tier-select" title="Tier level (1 rings first)">
              <option v-for="n in 5" :key="n" :value="n">{{ n }}</option>
            </select>
            <div class="row-actions">
              <button class="btn-icon small" @click="moveAgent(index, -1)" :disabled="index === 0">↑</button>
              <button class="btn-icon small" @click="moveAgent(index, 1)" :disabled="index === form.agents.length - 1">↓</button>
              <button class="remove-btn" @click="removeAgent(index)">×</button>
            </div>
          </div>
          <div v-for="agent in otherAgents" :key="'a' + agent.id" class="agent-row">
            <span class="agent-name">{{ agent.agent_name }} <span class="help-text">(not linked to an extension)</span></span>
            <span class="col-tier">{{ agent.tier_level }}</span>
            <div class="row-actions">
              <button class="remove-btn" @click="removeOtherAgent(agent)">×</button>
            </div>
          </div>
        </div>
        <p v-else class="text-muted text-xs">No agents assigned yet.</p>
      </div>
    </div>

    <div class="form-section">
      <h3>3. Settings</h3>
      <div class="form-grid">
        <div class="form-group">
          <label>Max Wait Time (sec)</label>
          <input type="number" v-model.number="form.max_wait_time" class="input-field" min="0" placeholder="0 (Unlimited)">
        </div>
        <div class="form-group">
          <label>Max Wait With No Agents (sec)</label>
          <input type="number" v-model.number="form.max_wait_time_no_agent" class="input-field" min="0" placeholder="0 (Unlimited)">
        </div>
      </div>

      <div class="form-group" style="margin-top: 12px">
        <label>Music on Hold</label>
        <select v-model="form.moh_sound" class="input-field">
          <option value="">System Default</option>
          <option v-if="form.moh_sound" :value="form.moh_sound">{{ form.moh_sound }}</option>
        </select>
      </div>
    </div>

    <div class="form-section">
      <h3>4. Announcements</h3>

      <div class="form-group">
        <label class="checkbox-label">
          <input type="checkbox" v-model="form.announce_position" />
          Announce caller's position in queue
        </label>
      </div>

      <div class="form-group">
        <label class="checkbox-label">
          <input type="checkbox" v-model="form.announce_wait_time" />
          Announce estimated wait time
        </label>
      </div>

      <div class="form-group" v-if="form.announce_position">
        <label>Position Announcement Frequency (seconds)</label>
        <input type="number" v-model.number="form.announce_frequency" class="input-field" min="0" max="600" />
      </div>
    </div>

    <!-- ESCALATION & FAILOVER -->
    <div class="form-section">
      <h3>5. Escalation & Failover</h3>

      <div class="escalation-rules">
        <label class="checkbox-label">
          <input type="checkbox" v-model="form.tier_rules_apply" />
          Escalate through agent tiers
        </label>
        <div class="rule-row" v-if="form.tier_rules_apply" style="margin-top: 8px">
           <span class="rule-label">Ring the next tier after a caller waits</span>
           <input type="number" class="input-field small-input" v-model.number="form.tier_rule_wait_sec" min="0" placeholder="30">
           <span class="rule-label">seconds per tier level</span>
        </div>
      </div>

      <div class="divider"></div>

      <div class="form-group">
        <label>Failover Destination</label>
        <span class="help-text">Where to send calls if max wait time reached or no agents available.</span>
        <div class="input-group">
           <select v-model="form.exit_action" class="input-field" style="width: 140px">
              <option value="hangup">Hang up</option>
              <option v-if="moduleOptionVisible('voicemail', form.exit_action)" value="voicemail">{{ moduleOptionLabel('voicemail', 'Voicemail') }}</option>
              <option value="extension">Extension</option>
              <option v-if="moduleOptionVisible('queue', form.exit_action)" value="queue">{{ moduleOptionLabel('queue', 'Queue') }}</option>
              <option value="ring_group">Ring Group</option>
              <option value="ivr">IVR</option>
           </select>
           <select v-if="form.exit_action === 'extension' || form.exit_action === 'voicemail'" v-model="form.exit_destination" class="input-field">
              <option value="" disabled>Select extension...</option>
              <option v-if="form.exit_destination && !availableAgents.some(e => e.extension === form.exit_destination)" :value="form.exit_destination">{{ form.exit_destination }}</option>
              <option v-for="ext in availableAgents" :key="ext.id" :value="ext.extension">
                {{ ext.extension }} - {{ ext.name || 'Extension' }}
              </option>
           </select>
           <input v-else-if="form.exit_action !== 'hangup'" v-model="form.exit_destination" class="input-field" placeholder="Number">
        </div>
      </div>
    </div>

    <div class="form-actions">
      <button class="btn-primary large" :disabled="!isValid || saving" @click="saveQueue">
        {{ isNew ? 'Create Queue' : 'Save Queue' }}
      </button>
    </div>
  </div>
</template>

<script setup>
import { moduleOptionVisible, moduleOptionLabel, defaultDestType } from '@/services/modules'
import { ref, computed, onMounted, inject } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { queuesAPI, extensionsAPI } from '../../services/api'

const toast = inject('toast')
const router = useRouter()
const route = useRoute()
const isNew = computed(() => route.params.id === 'new' || !route.params.id)
const saving = ref(false)

// mod_callcenter strategies.
const strategies = [
  { value: 'ring-all', label: 'Ring All', hint: 'Ring every available agent at once.' },
  { value: 'longest-idle-agent', label: 'Longest Idle Agent', hint: 'Ring the agent who has been idle longest.' },
  { value: 'round-robin', label: 'Round Robin', hint: 'Ring agents in turn, continuing after the last one that answered.' },
  { value: 'top-down', label: 'Top Down', hint: 'Always start from the first agent in the list.' },
  { value: 'agent-with-least-talk-time', label: 'Least Talk Time', hint: 'Ring the agent with the least talk time.' },
  { value: 'agent-with-fewest-calls', label: 'Fewest Calls', hint: 'Ring the agent who has taken the fewest calls.' },
  { value: 'sequentially-by-agent-order', label: 'Sequential by Agent Order', hint: 'Ring agents one at a time in tier and list order.' },
  { value: 'ring-progressively', label: 'Ring Progressively', hint: 'Ring agents in order, adding one more at each step while the previous keep ringing.' },
  { value: 'random', label: 'Random', hint: 'Ring agents in random order.' },
]
// Values older versions of this form stored.
const legacyStrategy = { simultaneous: 'ring-all', 'longest-idle': 'longest-idle-agent' }

const form = ref({
  name: '',
  extension: '',
  strategy: 'longest-idle-agent',
  enabled: true,
  agents: [], // { extension_id, tier_level }
  max_wait_time: 0,
  max_wait_time_no_agent: 90,
  moh_sound: '',
  announce_position: true,
  announce_wait_time: false,
  announce_frequency: 30,
  tier_rules_apply: false,
  tier_rule_wait_sec: 30,
  exit_action: defaultDestType('voicemail', 'hangup'),
  exit_destination: '',
})

// Agents added through the agent API with a custom contact, not tied to an
// extension; the queue API leaves them alone.
const otherAgents = ref([])

const selectedAgent = ref('')
const availableAgents = ref([])

const unassignedExtensions = computed(() =>
  availableAgents.value.filter(e => !form.value.agents.some(a => a.extension_id === e.id))
)

const isValid = computed(() => {
  return form.value.name && form.value.extension
})

const agentLabel = (agent) => {
  const ext = availableAgents.value.find(e => e.id === agent.extension_id)
  if (ext) return `${ext.extension} - ${ext.name || 'Extension'}`
  return agent.agent_name || `Extension #${agent.extension_id}`
}

const addAgent = () => {
  if (selectedAgent.value && !form.value.agents.some(a => a.extension_id === selectedAgent.value)) {
    form.value.agents.push({ extension_id: selectedAgent.value, tier_level: 1 })
  }
  selectedAgent.value = ''
}

const moveAgent = (index, direction) => {
  const list = form.value.agents
  const newIndex = index + direction
  if (newIndex >= 0 && newIndex < list.length) {
    ;[list[index], list[newIndex]] = [list[newIndex], list[index]]
  }
}

const removeAgent = (index) => {
  form.value.agents.splice(index, 1)
}

const removeOtherAgent = async (agent) => {
  try {
    await queuesAPI.removeAgent(route.params.id, agent.id)
    otherAgents.value = otherAgents.value.filter(a => a.id !== agent.id)
  } catch (err) {
    toast?.error(err.message, 'Failed to remove agent')
  }
}

const loadAgents = async () => {
  try {
    const response = await extensionsAPI.list()
    availableAgents.value = Array.isArray(response.data) ? response.data : (response.data?.data || [])
  } catch (err) {
    console.error('Failed to load agents:', err)
  }
}

const saveQueue = async () => {
  saving.value = true
  try {
    const f = form.value
    const payload = {
      name: f.name,
      extension: f.extension,
      strategy: f.strategy,
      enabled: f.enabled,
      // Order within the list is the tier position.
      agents: f.agents.map((a, i) => ({ extension_id: a.extension_id, tier_level: a.tier_level || 1, tier_position: i + 1 })),
      max_wait_time: Number(f.max_wait_time) || 0,
      max_wait_time_no_agent: Number(f.max_wait_time_no_agent) || 0,
      moh_sound: f.moh_sound,
      tier_rules_apply: f.tier_rules_apply,
      tier_rule_wait_sec: Number(f.tier_rule_wait_sec) || 0,
      exit_action: f.exit_action,
      exit_destination: f.exit_action === 'hangup' ? '' : f.exit_destination,
      announce_position: f.announce_position,
      announce_wait_time: f.announce_wait_time,
      announce_frequency: Number(f.announce_frequency) || 0,
    }
    if (isNew.value) {
      await queuesAPI.create(payload)
      toast?.success(`Queue "${f.name}" created`)
    } else {
      await queuesAPI.update(route.params.id, payload)
      toast?.success(`Queue "${f.name}" updated`)
    }
    router.push('/admin/queues')
  } catch (err) {
    toast?.error(err.message, 'Failed to save queue')
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  loadAgents()
  if (!isNew.value && route.params.id) {
    try {
      const res = await queuesAPI.get(route.params.id)
      const d = res.data
      const agents = d.agents || []
      form.value = {
        name: d.name || '',
        extension: d.extension || '',
        strategy: legacyStrategy[d.strategy] || d.strategy || 'longest-idle-agent',
        enabled: d.enabled ?? true,
        agents: agents.filter(a => a.extension_id).map(a => ({
          extension_id: a.extension_id,
          tier_level: a.tier_level || 1,
          agent_name: a.agent_name,
        })),
        max_wait_time: d.max_wait_time ?? 0,
        max_wait_time_no_agent: d.max_wait_time_no_agent ?? 90,
        moh_sound: d.moh_sound === 'default' ? '' : (d.moh_sound || ''),
        announce_position: d.announce_position ?? true,
        announce_wait_time: d.announce_wait_time ?? false,
        announce_frequency: d.announce_frequency ?? 30,
        tier_rules_apply: d.tier_rules_apply ?? false,
        tier_rule_wait_sec: d.tier_rule_wait_sec ?? 30,
        exit_action: d.exit_action || 'hangup',
        exit_destination: d.exit_destination || '',
      }
      otherAgents.value = agents.filter(a => !a.extension_id)
    } catch (err) {
      toast?.error(err.message, 'Failed to load queue')
    }
  }
})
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

.form-section {
  margin-bottom: var(--spacing-xl);
}

.form-section h3 {
  font-size: var(--text-md);
  color: var(--text-primary);
  font-weight: 600;
  margin-bottom: var(--spacing-md);
  border-bottom: 1px solid var(--border-color);
  padding-bottom: 8px;
}

.checkbox-label {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-sm);
  color: var(--text-primary);
  text-transform: none;
  letter-spacing: normal;
  font-weight: 500;
  cursor: pointer;
}

.checkbox-label input[type="checkbox"] {
  width: 18px;
  height: 18px;
  cursor: pointer;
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
  margin-bottom: var(--spacing-md);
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
.input-field:focus { border-color: var(--primary-color); }

.agent-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}

.agent-tag {
  align-items: center;
  gap: 6px;
}

.agent-list {
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  overflow: hidden;
}

.list-header {
  display: flex;
  background: var(--bg-app);
  padding: 8px 12px;
  border-bottom: 1px solid var(--border-color);
  font-size: 11px;
  font-weight: 700;
  color: var(--text-muted);
  text-transform: uppercase;
}
.col-agent { flex: 1; }
.col-tier { width: 64px; text-align: center; }
.col-actions { width: 80px; text-align: right; }
.tier-select { width: 64px; padding: 4px 6px; margin: 0 8px; }
.agent-name { flex: 1; }

.agent-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 12px;
  border-bottom: 1px solid var(--border-color);
  background: white;
}
.agent-row:last-child { border-bottom: none; }

.row-actions { display: flex; gap: 4px; }
.btn-icon.small { 
  background: var(--bg-app); border: 1px solid var(--border-color); 
  width: 24px; height: 24px; padding: 0; display: flex; align-items: center; justify-content: center;
  border-radius: 4px; cursor: pointer; color: var(--text-main);
}
.btn-icon.small:disabled { opacity: 0.3; cursor: default; }
.btn-icon.small:hover:not(:disabled) { background: white; border-color: var(--primary-color); }

.help-text { font-size: 10px; color: var(--text-muted); }
.small-input { width: 60px; text-align: center; }
.auto-width { width: auto; }
.divider { height: 1px; background: var(--border-color); margin: 16px 0; }

.escalation-rules {
  background: var(--bg-app);
  padding: 12px;
  border-radius: var(--radius-sm);
  border: 1px dashed var(--border-color);
}
.rule-row { display: flex; align-items: center; gap: 8px; font-size: var(--text-sm); }
.rule-label { font-weight: 500; color: var(--text-main); }

.remove-btn {
  background: none;
  border: none;
  color: var(--text-muted);
  cursor: pointer;
  font-weight: bold;
}
.remove-btn:hover { color: var(--status-bad); }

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
</style>
