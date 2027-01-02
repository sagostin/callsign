// A queue's survey (models.QueueSurvey) as its form edits it.
let key = 0

export const newQuestion = (q = {}) => ({ key: ++key, name: q.name || '', text: q.text || '', sound: q.sound || '', recorded: !!q.sound })

export const surveyFromServer = (d = {}) => ({
  on: !!d.survey_on, days: d.survey_days || 30, questions: (d.survey_questions || []).map(newQuestion),
})

export const surveyToServer = (s) => ({
  survey_on: s.on,
  survey_days: Number(s.days) || 30,
  // What was being written when it was turned off is kept if it's whole.
  survey_questions: s.questions.filter((q) => s.on || !questionError(q)).map((q) => ({
    name: q.name.trim(), text: q.text.trim(), sound: q.recorded ? q.sound : '',
  })),
})

function questionError(q) {
  if (!q.name.trim()) return 'needs a name'
  if (q.recorded ? !q.sound : !q.text.trim()) return q.recorded ? 'needs a recording' : 'needs the words callers hear'
  return ''
}

// What is missing from the survey, or ''.
export function surveyError(s) {
  if (!s.on) return ''
  const names = s.questions.map((q) => q.name.trim().toLowerCase())
  for (const [i, q] of s.questions.entries()) {
    const problem = questionError(q)
    if (problem) return `Survey question ${i + 1} ${problem}`
    if (names.indexOf(names[i]) !== i) return `Two survey questions are called "${q.name.trim()}"`
  }
  return ''
}
