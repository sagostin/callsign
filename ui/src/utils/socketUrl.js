// The address of one of the API's WebSockets. api is VITE_API_URL: a path on
// this site, like /api, or a whole address when the API is somewhere else.
export function socketUrl(path, query = {}, api = import.meta.env?.VITE_API_URL, page = window.location.href) {
  const url = new URL((api || '/api') + path, page)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  for (const [name, value] of Object.entries(query)) url.searchParams.set(name, value)
  return url.href
}
