<template>
  <div class="palette">
    <div class="palette-header">
      <h3 class="palette-title">Steps</h3>
      <button class="help-btn" title="What each step does" @click="showHelp = true">?</button>
    </div>
    <p class="palette-hint">Drag a step onto the canvas, then drag from its outputs to the next step.</p>

    <template v-for="group in groups" :key="group.id">
      <div class="section-label">{{ group.label }}</div>
      <div class="modules-grid">
        <div
          v-for="module in group.items"
          :key="module.type"
          class="module-item"
          :class="module.color"
          draggable="true"
          :title="module.help || module.label"
          @dragstart="onDragStart($event, module)"
        >
          <component :is="module.icon" class="module-icon" />
          <span>{{ module.label }}</span>
        </div>
      </div>
    </template>

    <!-- Help -->
    <div v-if="showHelp" class="help-modal-overlay" @click.self="showHelp = false">
      <div class="help-modal">
        <div class="help-header">
          <h3>Steps</h3>
          <button aria-label="Close" class="close-btn" @click="showHelp = false">×</button>
        </div>
        <div class="help-content">
          <p class="help-note">
            CallSign's IVR engine runs this flow on every call to the menu's extension, starting at <b>Start</b>.
            Each step ends by following one of its outputs; an output that isn't connected ends the call.
            Steps that send the call somewhere (the last group) end the flow.
          </p>
          <div v-for="group in groups" :key="group.id" class="help-section">
            <h4>{{ group.label }}</h4>
            <dl>
              <template v-for="m in group.items" :key="m.type">
                <dt>{{ m.label }}</dt>
                <dd>{{ m.help || destHelp(m) }}</dd>
              </template>
            </dl>
          </div>
          <div class="help-section">
            <h4>Variables</h4>
            <p class="help-note">
              Text fields can use <code>${caller_id}</code>, <code>${caller_name}</code>, <code>${destination}</code>,
              <code>${caller_input}</code> (the keys pressed in the last Menu step), and anything a Set Variable or
              Web Request step stored.
            </p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { isModuleEnabled } from '@/services/modules'
import { NODE_TYPES, PALETTE_GROUPS } from './ivrNodes'

const showHelp = ref(false)

// Steps whose module is off for the tenant can't be added.
const groups = computed(() => PALETTE_GROUPS.map((g) => ({
  ...g,
  items: Object.entries(NODE_TYPES)
    .filter(([, t]) => t.group === g.id && (!t.module || isModuleEnabled(t.module)))
    .map(([type, t]) => ({ type, ...t })),
})))

const destHelp = (m) => (m.type === 'hangup' ? 'Ends the call.' : `Sends the call to a ${m.label.toLowerCase()}.`)

const onDragStart = (event, module) => {
  event.dataTransfer.effectAllowed = 'copy'
  event.dataTransfer.setData('application/json', JSON.stringify({ type: module.type }))
}
</script>

<style scoped>
.palette {
  width: 200px;
  border-right: 1px solid var(--border-color);
  background: white;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  overflow-y: auto;
}

.palette-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 8px;
}

.palette-title {
  font-size: 12px;
  font-weight: 700;
  color: var(--text-primary);
  margin: 0;
}

.help-btn {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 1px solid var(--border-color);
  background: white;
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
  color: var(--text-muted);
}
.help-btn:hover { background: var(--primary-color); color: white; border-color: var(--primary-color); }

.palette-hint { font-size: 10px; color: var(--text-muted); margin: 0 0 4px; line-height: 1.4; }

.section-label {
  font-size: 9px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
  margin-top: 10px;
  margin-bottom: 4px;
  letter-spacing: 0.05em;
}

.modules-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px;
}

.module-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  background: var(--bg-app);
  border: 1px solid var(--border-color);
  border-radius: 6px;
  padding: 8px 4px;
  cursor: grab;
  font-size: 9px;
  font-weight: 500;
  color: var(--text-main);
  transition: all 0.15s;
  gap: 3px;
}

.module-icon {
  width: 14px;
  height: 14px;
}

.module-item:hover {
  border-color: var(--primary-color);
  background: white;
  box-shadow: var(--shadow-sm);
  transform: translateY(-1px);
}

.module-item:active { cursor: grabbing; }

/* Node Colors */
.module-item.amber { border-left: 2px solid #f59e0b; }
.module-item.amber:hover { background: #fffbeb; color: #b45309; }

.module-item.blue { border-left: 2px solid #3b82f6; }
.module-item.blue:hover { background: #eff6ff; color: #1d4ed8; }

.module-item.purple { border-left: 2px solid #8b5cf6; }
.module-item.purple:hover { background: #f5f3ff; color: #6d28d9; }

.module-item.indigo { border-left: 2px solid #6366f1; }
.module-item.indigo:hover { background: #eef2ff; color: #4338ca; }

.module-item.pink { border-left: 2px solid #ec4899; }
.module-item.pink:hover { background: #fdf2f8; color: #be185d; }

.module-item.green { border-left: 2px solid #22c55e; }
.module-item.green:hover { background: #f0fdf4; color: #16a34a; }

.module-item.cyan { border-left: 2px solid #06b6d4; }
.module-item.cyan:hover { background: #ecfeff; color: #0891b2; }

.module-item.teal { border-left: 2px solid #14b8a6; }
.module-item.teal:hover { background: #f0fdfa; color: #0d9488; }

.module-item.orange { border-left: 2px solid #f97316; }
.module-item.orange:hover { background: #fff7ed; color: #c2410c; }

.module-item.slate { border-left: 2px solid #64748b; }
.module-item.slate:hover { background: #f8fafc; color: #475569; }

.module-item.red { border-left: 2px solid #ef4444; }
.module-item.red:hover { background: #fef2f2; color: #dc2626; }

/* Help Modal */
.help-modal-overlay {
  position: fixed;
  inset: 0;
  background: rgba(0,0,0,0.5);
  z-index: 200;
  display: flex;
  align-items: center;
  justify-content: center;
}

.help-modal {
  background: white;
  border-radius: 12px;
  width: 90%;
  max-width: 600px;
  max-height: 80vh;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.help-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border-color);
}
.help-header h3 { margin: 0; font-size: 16px; }
.close-btn {
  width: 28px;
  height: 28px;
  border: none;
  background: var(--bg-app);
  border-radius: 6px;
  font-size: 18px;
  cursor: pointer;
}

.help-content {
  padding: 20px;
  overflow-y: auto;
}

.help-section {
  margin-bottom: 20px;
}
.help-section h4 {
  font-size: 12px;
  font-weight: 700;
  color: var(--primary-color);
  margin: 0 0 8px;
  text-transform: uppercase;
}

.help-section dl {
  margin: 0;
}
.help-section dt {
  font-weight: 600;
  font-size: 12px;
  margin-top: 8px;
}
.help-section dd {
  margin: 2px 0 0 0;
  font-size: 11px;
  color: var(--text-muted);
  line-height: 1.4;
}

.help-note {
  font-size: 11px;
  color: var(--text-muted);
  margin-bottom: 8px;
}

.help-section ul {
  margin: 0;
  padding-left: 16px;
  font-size: 11px;
  color: var(--text-muted);
}
.help-section li { margin-bottom: 4px; }
</style>
