<template>
  <DestinationPicker :type="type" :target="number" :allowed-types="SEND_TYPES" :label="label"
    :placeholder="type === 'external' ? 'Number with + and country code' : ''"
    @update:type="setType" @update:target="number = String($event)" />
</template>

<script setup>
// Where to send a call, kept as the number to dial.
import { ref, watch } from 'vue'
import DestinationPicker from '@/components/common/DestinationPicker.vue'
import { useDestinations } from '@/services/destinations'
import { SEND_TYPES, useCallHandlingText } from '@/services/callHandling'

defineProps({ label: { type: String, default: 'Send to' } })
const number = defineModel({ type: String, default: '' })
const { destinationState: ds } = useDestinations()
const { itemOf } = useCallHandlingText()

const type = ref('')
const setType = (t) => { type.value = t; number.value = '' }
// A number that is nothing here any more shows as an extension "not found".
const typeOf = (n) => itemOf(n)?.type || (/^\+|^\d{7,}$/.test(n) ? 'external' : 'extension')
watch(() => [number.value, ds.loaded], ([n], old) => {
  if (n && (!type.value || (ds.loaded && !old?.[1]))) type.value = typeOf(n)
}, { immediate: true })
</script>
