// How long ago a returning caller may have dealt with someone.

const day = 24
export const spanText = (hours) => hours % day === 0 && hours > 0
  ? `${hours / day} ${hours === day ? 'day' : 'days'}`
  : `${hours} ${hours === 1 ? 'hour' : 'hours'}`

/** The choices, with the saved one among them. */
export function returnChoices(saved = 0) {
  const hours = [1, 4, 8, day, 3 * day, 7 * day, 30 * day]
  if (saved > 0 && !hours.includes(saved)) hours.push(saved)
  return hours.sort((a, b) => a - b).map((value) => ({ value, label: `In the last ${spanText(value).replace(/^1 /, '')}` }))
}

export const ringTimeError = (hours, sec) =>
  !hours || (Number.isInteger(sec) && sec >= 5 && sec <= 60) ? '' : 'Ring returning callers for 5 to 60 seconds'
