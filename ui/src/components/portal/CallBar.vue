<!-- The call, on every page but the dialer (which shows it itself). -->
<script setup>
import { computed, inject } from 'vue'
import { useRoute } from 'vue-router'
import { Phone, PhoneOff, Mic, MicOff } from 'lucide-vue-next'
import { CallState } from '@/services/sipService'
import { sip, isRinging, caller, answer } from '@/services/phone'
import { captions } from '@/services/captions'

const route = useRoute()
const toast = inject('toast')
const shown = computed(() => route.name !== 'PortalDialer' && sip.isOnCall.value)
const talking = computed(() => [CallState.ESTABLISHED, CallState.HOLDING].includes(sip.state.callState))
const number = computed(() => (sip.currentCall.remoteNumber !== caller() ? sip.currentCall.remoteNumber : ''))
const status = computed(() => {
  if (isRinging()) return 'Incoming call'
  if (!talking.value) return 'Connecting…'
  return `${sip.currentCall.onHold ? 'On hold' : 'On a call'} · ${sip.formattedDuration.value}`
})
const said = computed(() => captions.lines[captions.lines.length - 1])
</script>

<template>
  <div v-if="shown" class="call-bar" :class="{ ringing: isRinging() }">
    <div class="who" :role="isRinging() ? 'alert' : null">
      <strong>{{ caller() }}</strong>
      <span><template v-if="number">{{ number }} · </template>{{ status }}</span>
    </div>
    <template v-if="isRinging()">
      <button type="button" class="end" @click="sip.reject()"><PhoneOff /> Decline</button>
      <button type="button" class="take" @click="answer(toast)"><Phone /> Answer</button>
    </template>
    <template v-else>
      <router-link to="/dialer" class="open">Open dialer</router-link>
      <button v-if="talking" type="button" class="plain" :aria-pressed="sip.currentCall.muted" @click="sip.toggleMute()">
        <component :is="sip.currentCall.muted ? MicOff : Mic" /> {{ sip.currentCall.muted ? 'Unmute' : 'Mute' }}
      </button>
      <button type="button" class="end" @click="sip.hangup()"><PhoneOff /> End</button>
      <p v-if="said" class="said"><span><strong>{{ said.mine ? 'You' : said.speaker || 'Them' }}</strong> {{ said.text }}</span></p>
    </template>
  </div>
</template>

<style scoped>
.call-bar {
  display: flex; align-items: center; flex-wrap: wrap; gap: 8px; padding: 10px 24px;
  background: white; border-bottom: 1px solid var(--border-color);
}
.call-bar.ringing { background: #f0fdf4; }
.who { flex: 1; min-width: 140px; display: flex; flex-direction: column; font-size: 14px; }
.who span { font-size: 12px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
button {
  display: inline-flex; align-items: center; gap: 6px; min-height: 36px; padding: 0 14px;
  border: 1px solid transparent; border-radius: 8px; font: inherit; font-size: 13px; font-weight: 600; cursor: pointer;
}
button svg { width: 16px; height: 16px; }
.take { background: #15803d; color: white; }
.end { background: #b91c1c; color: white; }
.plain { background: white; border-color: var(--border-color); color: var(--text-primary); }
.open { font-size: 13px; font-weight: 600; color: var(--primary-color); padding: 8px; }
/* The end of a long line is the newest part */
.said { flex-basis: 100%; max-height: 2.9em; margin: 0; display: flex; flex-direction: column-reverse; overflow: hidden; font-size: 13px; line-height: 1.45; color: var(--text-muted); overflow-wrap: anywhere; }
@media (max-width: 768px) {
  .call-bar { padding: 10px 12px; }
}
</style>
