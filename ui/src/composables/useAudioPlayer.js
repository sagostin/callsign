// Plays one sound of a page at a time.
//   const { playing, toggle } = useAudioPlayer()
//   toggle('rec-4', '/audio-library/4/stream')
// playing is the key of what plays now, '' for nothing.
import { inject, onBeforeUnmount, ref } from 'vue'
import { mediaObjectUrl, revokeMediaUrl } from '@/services/media'

export function useAudioPlayer() {
  const toast = inject('toast', null)
  const playing = ref('')
  let player = null
  let url = null

  const stop = () => {
    player?.pause()
    revokeMediaUrl(url)
    player = url = null
    playing.value = ''
  }

  const toggle = async (key, path, params) => {
    const same = playing.value === key
    stop()
    if (same) return
    playing.value = key
    try {
      const got = await mediaObjectUrl(path, params)
      if (playing.value !== key) return revokeMediaUrl(got) // stopped, or another one meanwhile
      url = got
      player = new Audio(url)
      player.onended = stop
      await player.play()
    } catch (e) {
      if (playing.value !== key) return
      stop()
      toast?.error(e.message, "It couldn't be played")
    }
  }

  onBeforeUnmount(stop)
  return { playing, toggle, stop }
}

// 65.2 → "1:05"
export const clock = (seconds) => {
  if (!seconds) return ''
  const s = Math.max(1, Math.round(seconds))
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
}

// Files uploaded together go one after the other: the server converts them.
export const MAX_AUDIO_MB = 25
export const tooBig = (file) => (file.size > MAX_AUDIO_MB * 1024 * 1024 ? `${file.name} is larger than ${MAX_AUDIO_MB} MB` : '')
