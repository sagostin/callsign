import api from './api'

// Recordings, greetings and music are behind the API's auth, which an
// <audio src> or a plain link can't send. These fetch the file with the
// session (token and tenant header, via the api instance) and hand back a
// blob URL the browser can play or save. Free the URL with revokeMediaUrl.

// Errors on a blob request come back as a Blob; read the API's message out.
async function mediaError(err) {
    const data = err?.data
    if (data instanceof Blob) {
        try {
            const body = JSON.parse(await data.text())
            return { status: err.status, message: body.error || body.message, code: body.code }
        } catch { /* not JSON */ }
    }
    return { status: err?.status, message: err?.message, code: data?.code }
}

// What the API said about a failed request for a file.
export const mediaMessage = async (err) => (await mediaError(err)).message

export async function fetchMediaBlob(path, params) {
    try {
        const res = await api.get(path, { params, responseType: 'blob' })
        return res.data
    } catch (err) {
        const e = await mediaError(err)
        const message = e.status === 404
            ? 'The audio file is missing.'
            : (e.message || 'Could not load the audio.')
        throw Object.assign(new Error(message), e, { message })
    }
}

export async function mediaObjectUrl(path, params) {
    return URL.createObjectURL(await fetchMediaBlob(path, params))
}

export function revokeMediaUrl(url) {
    if (url && url.startsWith('blob:')) URL.revokeObjectURL(url)
}

export async function downloadMedia(path, params, filename) {
    const url = await mediaObjectUrl(path, params)
    const link = document.createElement('a')
    link.href = url
    link.download = filename || 'audio'
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    setTimeout(() => URL.revokeObjectURL(url), 1000)
}
