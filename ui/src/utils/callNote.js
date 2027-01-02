// What someone is writing about a call, over what is stored. Wrap it in
// reactive(). send stores { result, note, version } and answers with the
// stored note.
const blank = { result: '', note: '', version: 0, by: '' }

export const noteDraft = (stored, send) => ({
  saved: { ...blank, ...stored },
  result: stored?.result || '',
  text: stored?.note || '',
  busy: false,
  error: '',
  clash: false, // someone else's change is in the way

  changed() {
    return this.result !== this.saved.result || this.text.trim() !== this.saved.note
  },

  // save says whether everything written is stored.
  async save() {
    if (this.busy) return false
    if (!this.changed()) return true
    this.busy = true
    this.error = ''
    this.clash = false
    try {
      this.saved = { ...blank, ...(await send({ result: this.result, note: this.text.trim(), version: this.saved.version })) }
      return !this.changed()
    } catch (err) {
      const answer = err.response?.data
      if (answer?.code === 'changed') {
        this.clash = true
        // Theirs is shown, and saving again goes over it.
        this.saved = { ...blank, ...answer.data }
        const theirs = [this.saved.result, this.saved.note].filter(Boolean).join(': ') || 'nothing'
        this.error = `${this.saved.by || 'Someone else'} changed this in the meantime to: “${theirs}”. Save again to replace it with yours.`
      } else {
        this.error = answer?.error || err.message
      }
      return false
    } finally {
      this.busy = false
    }
  },
})

// The results to pick from, with the one the call has if it's off the list.
export const resultChoices = (results, current) =>
  [...results.map((r) => r.name), ...(current && !results.some((r) => r.name === current) ? [current] : [])]
