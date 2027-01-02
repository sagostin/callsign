// The voices text can be read in, and how much may still be read this month.

export async function loadVoices(api) {
  const res = await api.voices()
  return { voices: res.data || [], providers: res._meta?.providers || [], default: res._meta?.default || '', spoken: res._meta?.spoken }
}

export const splitVoice = (voice) => {
  const i = voice.indexOf('|')
  return [voice.slice(0, i), voice.slice(i + 1)]
}

const providerOf = (list, voice) => list.providers.find((p) => p.id === splitVoice(voice)[0])
export const builtIn = (voice) => !voice || voice.startsWith('flite|')

// The longest text a voice reads at a time.
export const maxChars = (list, voice) => (builtIn(voice) ? 1200 : Math.min(5000, providerOf(list, voice)?.max_chars || 5000))

// What's left of the month's characters, for the voices that are counted:
// the built-in ones and the tenant's own providers aren't.
export function charsLeft(list, voice) {
  if (!list.spoken || builtIn(voice) || providerOf(list, voice)?.own) return null
  return Math.max(0, list.spoken.limit - list.spoken.used)
}
export function leftNote(list, voice) {
  const left = charsLeft(list, voice)
  return left === null ? '' : left ? `${left.toLocaleString()} characters left this month` : 'No characters left this month'
}
