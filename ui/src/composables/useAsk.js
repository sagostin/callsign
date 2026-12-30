// Questions in the app's own dialog (components/common/AskDialog.vue, mounted
// once in App.vue), instead of the browser's confirm() and prompt().
//
//   if (!(await askFirst(`Delete "${x.name}"? Its calls go elsewhere.`, 'Delete'))) return
//
// The message up to its first question mark is the heading, the rest goes
// below it. The button says what it does. It is red unless danger is false.
// Unlike confirm(), the page goes on meanwhile: whatever the answer is about
// has to be in variables of the caller's, not read again from the page.
import { shallowRef } from 'vue'

export const question = shallowRef(null)

function open(q) {
  question.value?.answer(null) // only one at a time; the older one is a no
  return new Promise((resolve) => {
    const mine = { ...q, answer: (value) => {
      if (question.value === mine) question.value = null
      resolve(value)
    } }
    question.value = mine
  })
}

function split(message) {
  // A question mark in a quoted name isn't the end of the question.
  const m = /^((?:"[^"]*"|[^"?])*\?)\s+([\s\S]+)$/.exec(message)
  return m ? { title: m[1], text: m[2] } : { title: message, text: '' }
}

// Resolves to true or false.
export const askFirst = (message, action, { danger = true, keep = 'Cancel' } = {}) =>
  open({ ...split(message), action, danger, keep }).then((v) => v === true)

// Resolves to what was typed, or null.
export const askText = (title, label, action) =>
  open({ title, text: '', label, action, danger: false, keep: 'Cancel' })

// For useUnsavedChanges and the pages with a check of their own.
export const askLeave = (message = 'Leave without saving? Your changes will be lost.') =>
  askFirst(message, 'Leave', { keep: 'Stay' })
