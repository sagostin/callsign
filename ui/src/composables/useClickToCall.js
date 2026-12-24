import { inject, ref } from 'vue'
import { liveAPI } from '../services/api'

// Click-to-call: ring the signed-in user's own phone, then connect it to
// the number once they pick up.
export function useClickToCall() {
  const toast = inject('toast', null)
  const ringing = ref('')

  const ringMyPhone = async (number) => {
    if (!number || ringing.value) return
    ringing.value = number
    try {
      const res = await liveAPI.originate('', number)
      toast?.success(`Ringing your phone (${res.from}). Pick up to call ${number}.`)
    } catch (err) {
      toast?.error(err.response?.data?.error || 'Couldn\'t ring your phone')
    } finally {
      setTimeout(() => { ringing.value = '' }, 3000)
    }
  }

  return { ringMyPhone, ringing }
}
