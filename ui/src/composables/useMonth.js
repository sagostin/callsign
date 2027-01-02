// "2026-12" as "December 2026".
export const monthName = (month) => {
  const [y, m] = month.split('-').map(Number)
  return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
}

// The last n months, newest first, as the API counts them (UTC).
export const lastMonths = (n, now = new Date()) => Array.from({ length: n }, (_, i) =>
  new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - i, 1)).toISOString().slice(0, 7))
