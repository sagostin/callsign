// The sounds an AudioPicker can offer: phrases, the Audio page's recordings (its own and shared), older recordings,
// the tenant's own sounds and the stock ones. Call it in the page that
// holds the picker; it provides the lists to it. With system, what every
// tenant can play.
import { provide, reactive } from 'vue'
import { audioAPI, recordingsAPI, sharedAudioAPI, tenantMediaAPI } from '@/services/api'

const SOUNDS_ROOT = '/usr/share/freeswitch/sounds'

const asList = (v) => (Array.isArray(v) ? v : [])

// The absolute path FreeSWITCH plays for a recording. The API's
// playback_path when it sends one, else media_files.path (relative to the
// sound directory: tenants/<id>/media/<type>/<file>).
const libraryPath = (f) => f.playback_path || (String(f.path || '').startsWith('/') ? f.path : `${SOUNDS_ROOT}/${f.path}`)

// Sound tree → stock sounds as the channel's sound prefix sees them
// ("en/us/callie/ivr/8000/ivr-welcome.wav" → "ivr/ivr-welcome.wav"), and
// the tenant's own uploads outside the Audio page (custom:<path>).
function collectSounds(tree) {
  const system = new Set()
  const custom = new Set()
  const walk = (nodes) => {
    for (const n of asList(nodes)) {
      if (n.type === 'directory') { walk(n.children); continue }
      if (!/\.(wav|mp3|ogg)$/i.test(n.name || '')) continue
      if (n.source === 'tenant') {
        if (!String(n.path).startsWith('media/')) custom.add(n.path) // media/ is the Audio page
        continue
      }
      const parts = String(n.path || '').split('/')
      if (parts.length >= 5 && /^[a-z]{2}$/.test(parts[0])) {
        system.add(parts.slice(3).filter((p) => !/^\d+$/.test(p)).join('/'))
      } else {
        system.add(`${SOUNDS_ROOT}/${n.path}`)
      }
    }
  }
  walk(tree)
  return { system: [...system].sort(), custom: [...custom].sort() }
}

export function usePlayableAudio({ system = false } = {}) {
  const audio = reactive({ library: [], recordings: [], customSounds: [], systemSounds: [], phrases: [], loading: true })
  provide('flowAudio', audio)

  async function loadAudio() {
    const api = system ? sharedAudioAPI : audioAPI
    const none = Promise.resolve({ data: [] })
    const [lib, rec, sounds, phrases] = await Promise.allSettled([
      api.list(),
      system ? none : recordingsAPI.list(),
      system ? api.prompts() : tenantMediaAPI.listSounds(),
      api.phrases(),
    ])
    if (phrases.status === 'fulfilled') audio.phrases = asList(phrases.value.data)
    if (lib.status === 'fulfilled') {
      audio.library = asList(lib.value.data)
        .filter((f) => f.path || f.playback_path)
        .map((f) => ({ id: f.id, shared: f.shared, name: f.name || f.filename, path: libraryPath(f) }))
        .sort((a, b) => a.name.localeCompare(b.name))
    }
    if (rec.status === 'fulfilled') {
      audio.recordings = asList(rec.value.data).filter((r) => r.enabled !== false).map((r) => ({ id: r.id, name: r.name || r.file_name }))
    }
    if (sounds.status === 'fulfilled' && system) {
      audio.systemSounds = asList(sounds.value.data).map((p) => p.path)
    } else if (sounds.status === 'fulfilled') {
      const { system, custom } = collectSounds(sounds.value.data)
      audio.systemSounds = system
      // Greetings made on the old AI Greetings page are recordings now.
      audio.customSounds = custom.filter((p) => !audio.library.some((f) => f.path.endsWith(`/${p}`)))
    }
    audio.loading = false
  }

  audio.reload = loadAudio // after making one in place
  return { audio, loadAudio }
}
