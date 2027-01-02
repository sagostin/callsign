import axios from 'axios'
import { activeTenantId, forgetTenant } from './tenantContext'

// Create axios instance with base configuration
const api = axios.create({
    baseURL: import.meta.env.VITE_API_URL || '/api',
    timeout: 30000,
    headers: {
        'Content-Type': 'application/json',
    },
})

// Request interceptor - adds auth token
api.interceptors.request.use(
    (config) => {
        const token = localStorage.getItem('token')
        if (token) {
            config.headers.Authorization = `Bearer ${token}`
        }

        // Add tenant header if available
        // System pages never carry a tenant scope; tenant pages use this tab's tenant
        const tenantId = activeTenantId()
        if (tenantId) {
            config.headers['X-Tenant-ID'] = tenantId
        }

        return config
    },
    (error) => Promise.reject(error)
)

// Tokens last 15 minutes; the sign-in (session) behind them lasts longer.
// renewToken swaps the current token, even an expired one, for a fresh one
// while the session lives. Concurrent callers share one request.
let renewing = null
export function renewToken() {
    if (renewing) return renewing
    const current = localStorage.getItem('token')
    if (!current) return Promise.reject(new Error('Not signed in'))
    renewing = axios.post((import.meta.env.VITE_API_URL || '/api') + '/auth/refresh', {}, {
        headers: { Authorization: `Bearer ${current}` },
    }).then((r) => {
        localStorage.setItem('token', r.data.token)
        return r.data.token
    }).finally(() => { renewing = null })
    return renewing
}

// tokenExpiresIn is how long the stored token has left, in ms.
function tokenExpiresIn() {
    const t = localStorage.getItem('token')
    if (!t) return null
    try {
        const payload = JSON.parse(atob(t.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')))
        return payload.exp * 1000 - Date.now()
    } catch {
        return null
    }
}

// Renew ahead of time, so WebSockets that reconnect, and pages that read
// the token directly, always find a current one.
function renewIfDue() {
    const left = tokenExpiresIn()
    if (left !== null && left < 5 * 60 * 1000) renewToken().catch(() => {})
}
if (typeof window !== 'undefined') {
    setInterval(renewIfDue, 60 * 1000)
    document.addEventListener('visibilitychange', () => { if (!document.hidden) renewIfDue() })
}

// Response interceptor - handles errors and token refresh
api.interceptors.response.use(
    (response) => {
        // Backend wraps list/get responses in { data: [...] } via iris.Map.
        // Auto-unwrap so views can use response.data directly as the payload.
        const body = response.data
        if (body && typeof body === 'object' && !Array.isArray(body) && 'data' in body) {
            response.data = body.data
            // Preserve any sibling fields (e.g. "message", "box", "interval")
            const meta = { ...body }
            delete meta.data
            if (Object.keys(meta).length > 0) {
                response._meta = meta
            }
        }
        // Guard against null (Go nil slice serialises as JSON null)
        if (response.data === null || response.data === undefined) {
            response.data = []
        }
        return response
    },
    async (error) => {
        const originalRequest = error.config

        // Handle 401: renew the token from its session and try once more.
        // Sign-in requests answer 401 for a wrong password; those pass
        // through to the form.
        const url = originalRequest?.url || ''
        const isSignIn = /^\/?auth\/(login|admin\/login|extension\/login|refresh|password\/reset|mfa\/verify)/.test(url)
        if (error.response?.status === 401 && !originalRequest._retry && !isSignIn) {
            originalRequest._retry = true

            // Read user role before clearing auth to determine correct login page
            const userStr = localStorage.getItem('user')
            const user = userStr ? JSON.parse(userStr) : null
            const isAdmin = user && ['system_admin', 'tenant_admin'].includes(user.role)
            const loginPath = isAdmin ? '/admin/login' : '/login'

            try {
                const token = await renewToken()
                originalRequest.headers.Authorization = `Bearer ${token}`
                return api(originalRequest)
            } catch (refreshError) {
                // The server can't tell at the moment: still signed in.
                const status = refreshError.response?.status
                if (refreshError.isAxiosError && (!status || status === 429 || status >= 500)) return Promise.reject(refreshError)
                // The session has ended: sign in again
                localStorage.removeItem('token')
                localStorage.removeItem('user')
                forgetTenant()
                window.location.href = loginPath
                return Promise.reject(refreshError)
            }
        }

        // Two-step sign-in is required and not set up yet: this sign-in can
        // only set it up, so go there.
        if (error.response?.status === 403 && error.response?.data?.code === 'two_step_setup_required') {
            const user = JSON.parse(localStorage.getItem('user') || 'null')
            if (user && !user.two_step_setup_required) {
                localStorage.setItem('user', JSON.stringify({ ...user, two_step_setup_required: true }))
            }
            if (window.location.pathname !== '/setup-two-step') {
                window.location.href = '/setup-two-step'
            }
        }

        // Outside the admin's permission group: their access may have changed
        // since the pages last read it.
        if (error.response?.status === 403 && error.response?.data?.code === 'no_access') {
            window.dispatchEvent(new Event('access-refused'))
        }

        // Transform error for UI
        const errorMessage = error.response?.data?.error
            || error.response?.data?.message
            || error.message
            || 'An error occurred'

        return Promise.reject({
            status: error.response?.status,
            message: errorMessage,
            data: error.response?.data,
            // As axios has it: most pages read response.data.error or
            // response.status.
            response: error.response,
        })
    }
)

export default api

// =====================
// Auth API
// =====================
export const authAPI = {
    login: (username, password, domain) =>
        api.post('/auth/login', { username, password, domain }),

    adminLogin: (username, password, domain) =>
        api.post('/auth/admin/login', { username, password, domain }),

    extensionLogin: (extension, password, domain) =>
        api.post('/auth/extension/login', { extension, password, domain }),

    logout: () => api.post('/auth/logout'),

    // A forgotten password: whether the server can email a link, asking for
    // one, and setting the password with the token from it.
    passwordResetOptions: () => api.get('/auth/password/reset'),
    requestPasswordReset: (email) => api.post('/auth/password/reset', { email }),
    confirmPasswordReset: (token, password) => api.post('/auth/password/reset/confirm', { token, password }),

    getProfile: () => api.get('/auth/me'),

    changePassword: (currentPassword, newPassword) =>
        api.put('/auth/password', { current_password: currentPassword, new_password: newPassword }),

    refreshToken: () => api.post('/auth/refresh'),

    // Where you're signed in
    sessions: () => api.get('/auth/sessions'),
    endSession: (id) => api.delete(`/auth/sessions/${id}`),
    endOtherSessions: () => api.post('/auth/sessions/end-others'),

    // Two-step sign-in
    verifyMfa: (challenge, code) => api.post('/auth/mfa/verify', { challenge, code }),
    // Single sign-on: the providers for this domain, and trading the
    // callback's one-time code for the session
    ssoOptions: (domain) => api.get('/auth/sso/options', { params: { domain } }),
    ssoExchange: (code) => api.post('/auth/sso/exchange', { code }),
    mfa: () => api.get('/auth/mfa'),
    startTotp: (password) => api.post('/auth/mfa/totp', { password }),
    confirmTotp: (id, code) => api.post(`/auth/mfa/totp/${id}/confirm`, { code }),
    newRecoveryCodes: (password) => api.post('/auth/mfa/recovery-codes', { password }),
    turnOffMfa: (password) => api.post('/auth/mfa/off', { password }),
}

// =====================
// Extensions API
// =====================
export const extensionsAPI = {
    list: (params) => api.get('/extensions', { params }),
    get: (id) => api.get(`/extensions/${id}`),
    create: (data) => api.post('/extensions', data),
    // A CSV file. The field's name keeps its PINs out of the audit log
    checkImport: (text) => api.post('/extensions/import/check', { secret_text: text }),
    import: (text) => api.post('/extensions/import', { secret_text: text }, { timeout: 180000 }),
    update: (id, data) => api.put(`/extensions/${id}`, data),
    delete: (id) => api.delete(`/extensions/${id}`),
    getStatus: (id) => api.get(`/extensions/${id}/status`),
    // Presence, softphones and phones of every extension, by id
    statuses: (params) => api.get('/extensions/status', { params }),
    // Removes the extension's two-step sign-in, for a lost phone
    resetTwoStep: (id) => api.post(`/extensions/${id}/mfa/reset`),
    // Everything that rings for the extension: desk phones, softphones, apps
    endpoints: (id) => api.get(`/extensions/${id}/endpoints`),
    addToDevice: (id, data) => api.post(`/extensions/${id}/device-lines`, data),
    updateDeviceLine: (id, lineId, data) => api.put(`/extensions/${id}/device-lines/${lineId}`, data),
    updateDeviceConfigs: (id, list) => api.put(`/extensions/${id}/device-configs`, list),
    removeFromDevice: (id, lineId) => api.delete(`/extensions/${id}/device-lines/${lineId}`),
    // Call Handling Rules
    getCallHandling: (extId) => api.get(`/extensions/${extId}/call-handling`),
    getCallChoices: (extId) => api.get('/call-handling/choices', { params: { extension: extId } }),
    tryCallHandling: (extId, call) => api.post(`/extensions/${extId}/call-handling/try`, call),
    listCallRules: (extId) => api.get(`/extensions/${extId}/call-rules`),
    createCallRule: (extId, data) => api.post(`/extensions/${extId}/call-rules`, data),
    updateCallRule: (extId, ruleId, data) => api.put(`/extensions/${extId}/call-rules/${ruleId}`, data),
    deleteCallRule: (extId, ruleId) => api.delete(`/extensions/${extId}/call-rules/${ruleId}`),
    reorderCallRules: (extId, ruleIds) => api.post(`/extensions/${extId}/call-rules/reorder`, { rule_ids: ruleIds }),
}

// =====================
// Extension Profiles API
// =====================
export const classesOfServiceAPI = {
    list: () => api.get('/classes-of-service'),
    create: (data) => api.post('/classes-of-service', data),
    update: (id, data) => api.put(`/classes-of-service/${id}`, data),
    delete: (id) => api.delete(`/classes-of-service/${id}`),
}

// What the tenant's admins may see and change
export const permissionGroupsAPI = {
    list: () => api.get('/permission-groups'),
    create: (data) => api.post('/permission-groups', data),
    update: (id, data) => api.put(`/permission-groups/${id}`, data),
    delete: (id) => api.delete(`/permission-groups/${id}`),
}

export const extensionProfilesAPI = {
    list: () => api.get('/extension-profiles'),
    get: (id) => api.get(`/extension-profiles/${id}`),
    create: (data) => api.post('/extension-profiles', data),
    update: (id, data) => api.put(`/extension-profiles/${id}`, data),
    settings: (id) => api.get(`/extension-profiles/${id}/settings`),
    delete: (id) => api.delete(`/extension-profiles/${id}`),
    duplicate: (id) => api.post(`/extension-profiles/${id}/duplicate`),
    // Call Handling Rules
    getCallChoices: () => api.get('/call-handling/choices'),
    listCallRules: (profileId) => api.get(`/extension-profiles/${profileId}/call-rules`),
    createCallRule: (profileId, data) => api.post(`/extension-profiles/${profileId}/call-rules`, data),
    updateCallRule: (profileId, ruleId, data) => api.put(`/extension-profiles/${profileId}/call-rules/${ruleId}`, data),
    deleteCallRule: (profileId, ruleId) => api.delete(`/extension-profiles/${profileId}/call-rules/${ruleId}`),
    reorderCallRules: (profileId, ruleIds) => api.post(`/extension-profiles/${profileId}/call-rules/reorder`, { rule_ids: ruleIds }),
}


// Bridges: extension numbers that ring an outside SIP address. Only system
// admins can change them.
export const bridgesAPI = {
    list: () => api.get('/bridges'),
    create: (data) => api.post('/bridges', data),
    update: (id, data) => api.put(`/bridges/${id}`, data),
    delete: (id) => api.delete(`/bridges/${id}`),
}

// =====================
// Speed Dials API
// =====================
export const speedDialsAPI = {
    list: () => api.get('/speed-dials'),
    get: (id) => api.get(`/speed-dials/${id}`),
    create: (data) => api.post('/speed-dials', data),
    update: (id, data) => api.put(`/speed-dials/${id}`, data),
    delete: (id) => api.delete(`/speed-dials/${id}`),
}

// =====================
// Devices API
// =====================
// The phones and apps signed in now
export const signedInAPI = {
    list: () => api.get('/signed-in'),
    // keepOut: stop it from signing in again too, where can_keep_out says so
    signOut: (callId, keepOut = false) => api.post('/signed-in/sign-out', { call_id: callId, keep_out: keepOut }),
}

export const devicesAPI = {
    list: (params) => api.get('/devices', { params }),
    get: (id) => api.get(`/devices/${id}`),
    create: (data) => api.post('/devices', data),
    update: (id, data) => api.put(`/devices/${id}`, data),
    delete: (id) => api.delete(`/devices/${id}`),

    // Device actions
    // Through the phone's own registration; { all_on_lines: true } sends to
    // everything on its extension when it can't be told apart
    reprovision: (id, opts) => api.post(`/devices/${id}/reprovision`, opts || {}),
    reboot: (id, opts) => api.post(`/devices/${id}/reboot`, opts || {}),
    // Which phones are signed in: { "<id>": { registered, network_ip } }
    status: () => api.get('/devices/status'),
    assignUser: (id, userId) => api.post(`/devices/${id}/assign-user`, { user_id: userId }),
    assignProfile: (id, profileId) => api.post(`/devices/${id}/assign-profile`, { profile_id: profileId }),

    // Lines
    updateLines: (id, lines) => api.put(`/devices/${id}/lines`, lines),
    // The settings file a device would be given, saved or not
    preview: (data) => api.post('/devices/preview', data),

    // Call control
    hangup: (id) => api.post(`/devices/${id}/hangup`),
    transfer: (id, destination, type = 'blind') =>
        api.post(`/devices/${id}/transfer`, { destination, type }),
    hold: (id, hold = true) => api.post(`/devices/${id}/hold`, { hold }),
    dial: (id, number) => api.post(`/devices/${id}/dial`, { number }),
    callStatus: (id) => api.get(`/devices/${id}/call-status`),
}

// =====================
// Device Profiles API (tenant-level)
// =====================
export const deviceProfilesAPI = {
    list: (params) => api.get('/device-profiles', { params }),
    get: (id) => api.get(`/device-profiles/${id}`),
    create: (data) => api.post('/device-profiles', data),
    update: (id, data) => api.put(`/device-profiles/${id}`, data),
    delete: (id) => api.delete(`/device-profiles/${id}`),
}

// =====================
// Device Templates API (tenant-level, includes system templates)
// =====================
export const deviceTemplatesAPI = {
    list: (params) => api.get('/device-templates', { params }),
    get: (id) => api.get(`/device-templates/${id}`),
    create: (data) => api.post('/device-templates', data),
    update: (id, data) => api.put(`/device-templates/${id}`, data),
    delete: (id) => api.delete(`/device-templates/${id}`),
    // against: 'original' | 'upstream' | 'parent'; context: lines around changes (-1 = whole file)
    diff: (id, against = 'original', context = 3) => api.get(`/device-templates/${id}/diff`, {
        params: { against, context },
    }),
    export: (id, format = 'json') => api.get(`/device-templates/${id}/export`, {
        params: { format },
        responseType: 'blob',
    }),
}

// =====================
// Queues API
// =====================
export const queuesAPI = {
    list: (params) => api.get('/queues', { params }),
    get: (id) => api.get(`/queues/${id}`),
    create: (data) => api.post('/queues', data),
    update: (id, data) => api.put(`/queues/${id}`, data),
    delete: (id) => api.delete(`/queues/${id}`),
    // Agent management
    listAgents: (queueId) => api.get(`/queues/${queueId}/agents`),
    addAgent: (queueId, data) => api.post(`/queues/${queueId}/agents`, data),
    removeAgent: (queueId, agentId) => api.delete(`/queues/${queueId}/agents/${agentId}`),
    pauseAgent: (queueId, agentId) => api.post(`/queues/${queueId}/agents/${agentId}/pause`),
    unpauseAgent: (queueId, agentId) => api.post(`/queues/${queueId}/agents/${agentId}/unpause`),
    // Live: who waits, what each agent is doing, and callbacks
    wallboard: () => api.get('/queues/wallboard'),
    // What some agents can do that a caller may need: [{ id, name, extension_ids }]
    skills: () => api.get('/queues/skills'),
    saveSkills: (skills) => api.put('/queues/skills', { skills }),
    cancelCallback: (queueId, id) => api.post(`/queues/${queueId}/callbacks/${id}/cancel`),
}

// =====================
// Conferences API
// =====================
export const conferencesAPI = {
    list: (params) => api.get('/conferences', { params }),
    get: (id) => api.get(`/conferences/${id}`),
    create: (data) => api.post('/conferences', data),
    update: (id, data) => api.put(`/conferences/${id}`, data),
    delete: (id) => api.delete(`/conferences/${id}`),
    // Live conference control
    listLive: () => api.get('/conferences/live'),
    getLive: (name) => api.get(`/conferences/live/${name}`),
    muteMember: (name, memberId) => api.post(`/conferences/live/${name}/mute/${memberId}`),
    unmuteMember: (name, memberId) => api.post(`/conferences/live/${name}/unmute/${memberId}`),
    deafMember: (name, memberId) => api.post(`/conferences/live/${name}/deaf/${memberId}`),
    undeafMember: (name, memberId) => api.post(`/conferences/live/${name}/undeaf/${memberId}`),
    kickMember: (name, memberId) => api.post(`/conferences/live/${name}/kick/${memberId}`),
    lockConference: (name) => api.post(`/conferences/live/${name}/lock`),
    unlockConference: (name) => api.post(`/conferences/live/${name}/unlock`),
    startRecording: (name) => api.post(`/conferences/live/${name}/record/start`),
    stopRecording: (name) => api.post(`/conferences/live/${name}/record/stop`),
    muteAll: (name) => api.post(`/conferences/live/${name}/mute-all`),
    unmuteAll: (name) => api.post(`/conferences/live/${name}/unmute-all`),
    setFloor: (name, memberId) => api.post(`/conferences/live/${name}/floor/${memberId}`),
    // Conference stats & sessions
    getStats: (id) => api.get(`/conferences/${id}/stats`),
    // id 'all' is every room.
    getSessions: (id) => api.get(`/conferences/${id}/sessions`),
    getSessionParticipants: (sessionId) => api.get(`/conferences/sessions/${sessionId}/participants`),
}

// =====================
// IVR API
// =====================
export const ivrAPI = {
    listMenus: (params) => api.get('/ivr/menus', { params }),
    getMenu: (id) => api.get(`/ivr/menus/${id}`),
    createMenu: (data) => api.post('/ivr/menus', data),
    updateMenu: (id, data) => api.put(`/ivr/menus/${id}`, data),
    deleteMenu: (id) => api.delete(`/ivr/menus/${id}`),
    // Rings extension (one of the tenant's) and sends the answered call into the menu.
    testMenu: (id, extension) => api.post(`/ivr/menus/${id}/test`, { extension }),
}

// =====================
// Feature Codes API
// =====================
export const featureCodesAPI = {
    list: (params) => api.get('/feature-codes', { params }),
    listSystem: () => api.get('/feature-codes/system'),
    listModules: () => api.get('/feature-codes/modules'),
    listFunctions: () => api.get('/feature-codes/functions'),
    provision: (modules) => api.post('/feature-codes/provision', { modules }),
    deprovision: (modules) => api.delete('/feature-codes/deprovision', { data: { modules } }),
    get: (id) => api.get(`/feature-codes/${id}`),
    create: (data) => api.post('/feature-codes', data),
    update: (id, data) => api.put(`/feature-codes/${id}`, data),
    delete: (id) => api.delete(`/feature-codes/${id}`),
}

// Is a number (or a code's pattern) free in this tenant? exclude_kind and
// exclude_id skip the record being edited.
export const dialCodesAPI = {
    check: (params) => api.get('/dial-codes/check', { params }),
}

// Where a call can be sent: the destination types this tenant can use, each
// with its pickable items. usage lists what routes to one item.
// Use services/destinations.js (useDestinations) rather than calling list
// directly, so a page with many pickers fetches it once.
export const destinationsAPI = {
    list: () => api.get('/destinations'),
    usage: (type, target) => api.get('/destinations/usage', { params: { type, target } }),
}

// Call map: the tenant's routing as a graph, worked out from its numbers,
// menus, hours, groups, queues and extensions
export const callMapAPI = {
    get: () => api.get('/call-map'),
}

// =====================
// Time Conditions API
// =====================
export const timeConditionsAPI = {
    list: (params) => api.get('/time-conditions', { params }),
    get: (id) => api.get(`/time-conditions/${id}`),
    create: (data) => api.post('/time-conditions', data),
    update: (id, data) => api.put(`/time-conditions/${id}`, data),
    delete: (id) => api.delete(`/time-conditions/${id}`),
}

// =====================
// Holidays API
// =====================
export const holidaysAPI = {
    list: (params) => api.get('/holidays', { params }),
    get: (id) => api.get(`/holidays/${id}`),
    create: (data) => api.post('/holidays', data),
    update: (id, data) => api.put(`/holidays/${id}`, data),
    delete: (id) => api.delete(`/holidays/${id}`),
    sync: (id) => api.post(`/holidays/${id}/sync`),
}

// =====================
// Dial Code Check Utility
// =====================
export const checkDialCode = (code, type, excludeId = 0) =>
    api.post('/check-dial-code', { code, type, exclude_id: excludeId })

// =====================
// Call Flows API
// =====================
export const callFlowsAPI = {
    list: (params) => api.get('/call-flows', { params }),
    get: (id) => api.get(`/call-flows/${id}`),
    create: (data) => api.post('/call-flows', data),
    update: (id, data) => api.put(`/call-flows/${id}`, data),
    delete: (id) => api.delete(`/call-flows/${id}`),
    toggle: (id) => api.post(`/call-flows/${id}/toggle`),
}

// =====================
// Voicemail API
// =====================
export const voicemailAPI = {
    // With voicemail turned off for the tenant there are no mailboxes to pick:
    // answer with an empty list so forms that load it alongside other data
    // still open. Any other error still fails.
    listBoxes: (params) => api.get('/voicemail/boxes', { params }).catch((err) => {
        if (err?.data?.code === 'module_disabled') return { data: [] }
        throw err
    }),
    getBox: (ext) => api.get(`/voicemail/boxes/${ext}`),
    createBox: (data) => api.post('/voicemail/boxes', data),
    updateBox: (ext, data) => api.put(`/voicemail/boxes/${ext}`, data),
    deleteBox: (ext) => api.delete(`/voicemail/boxes/${ext}`),
    // Who is told about a new message, and how it went
    getOnCall: (ext) => api.get(`/voicemail/boxes/${ext}/on-call`),
    updateOnCall: (ext, data) => api.put(`/voicemail/boxes/${ext}/on-call`, data),
    listOnCallAlerts: () => api.get('/voicemail/on-call/alerts'),
    stopOnCallAlert: (id) => api.post(`/voicemail/on-call/alerts/${id}/stop`),
    // How the emails about messages went
    listEmails: () => api.get('/voicemail/emails'),
    retryEmail: (id) => api.post(`/voicemail/emails/${id}/retry`),
    // Messages
    listMessages: (ext) => api.get(`/voicemail/boxes/${ext}/messages`),
    getMessage: (id) => api.get(`/voicemail/messages/${id}`),
    deleteMessage: (id) => api.delete(`/voicemail/messages/${id}`),
    markRead: (id) => api.post(`/voicemail/messages/${id}/read`),
    transcribe: (id) => api.post(`/voicemail/messages/${id}/transcribe`),
    summarize: (id) => api.post(`/voicemail/messages/${id}/summarize`),
    streamUrl: (id) => `/api/voicemail/messages/${id}/stream`,
    // The greeting callers hear, when it isn't the standard one
    greeting: (ext) => api.get(`/voicemail/boxes/${ext}/greeting`, { responseType: 'blob' }),
    uploadGreeting: (ext, file) => {
        const data = new FormData()
        data.append('file', file)
        return api.post(`/voicemail/boxes/${ext}/greeting`, data, { headers: { 'Content-Type': 'multipart/form-data' } })
    },
    // Text read by a voice: {text, provider, voice_id, speed}
    speakGreeting: (ext, data) => api.post(`/voicemail/boxes/${ext}/greeting`, data, { timeout: 180000 }),
    resetGreeting: (ext) => api.delete(`/voicemail/boxes/${ext}/greeting`),
}

// =====================
// CDR API
// =====================
export const cdrAPI = {
    list: (params) => api.get('/cdr', { params }),
    get: (id) => api.get(`/cdr/${id}`),
    journey: (id) => api.get(`/cdr/${id}/journey`),
    export: (params) => api.get('/cdr/export', { params, responseType: 'blob' }),
    // note: { result, note, version }, over the version that was read
    setNote: (id, note) => api.put(`/cdr/${id}/note`, note),
    results: () => api.get('/cdr/results'),
    saveResults: (results) => api.put('/cdr/results', { results }),
}

// =====================
// Audit Log API
// =====================
export const auditLogAPI = {
    list: (params) => api.get('/audit-logs', { params }),
    export: (params) => api.get('/audit-logs/export', { params, responseType: 'blob' }),
}

// =====================
// Messaging API
// =====================
export const messagingAPI = {
    listConversations: (params) => api.get('/messaging/conversations', { params }),
    getConversation: (id) => api.get(`/messaging/conversations/${id}`),
    sendMessage: (data) => api.post('/messaging/send', data),
    // A text with attachments: a FormData with thread_id, body and media files.
    sendWithMedia: (form) => api.post('/messaging/send', form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 120000 }),
    attachment: (id) => api.get(`/messaging/attachments/${id}`, { responseType: 'blob' }),
    assign: (id, data) => api.put(`/messaging/conversations/${id}/assign`, data),
    setStatus: (id, data) => api.put(`/messaging/conversations/${id}/status`, data),
    markUnread: (id, data) => api.post(`/messaging/conversations/${id}/unread`, data),
    myNumbers: () => api.get('/messaging/my-numbers'),
    // Ready-made replies; _meta.name is the organization, for {name}.
    replies: () => api.get('/messaging/replies'),
    saveReplies: (replies) => api.put('/messaging/replies', { replies }),
}

// =====================
// Messaging Numbers API (tenant-level SMS/MMS number management)
// =====================
export const messagingNumbersAPI = {
    list: (params) => api.get('/messaging/numbers', { params }),
    configureSms: (id, data) => api.put(`/messaging/numbers/${id}/sms`, data),
    listAssignments: (id) => api.get(`/messaging/numbers/${id}/assignments`),
    assignNumber: (id, data) => api.post(`/messaging/numbers/${id}/assignments`, data),
    unassignNumber: (id, assignId) => api.delete(`/messaging/numbers/${id}/assignments/${assignId}`),
    getSettings: () => api.get('/messaging/settings'),
    updateSettings: (data) => api.put('/messaging/settings', data),
    listOptOuts: (params) => api.get('/messaging/opt-outs', { params }),
    deleteOptOut: (id) => api.delete(`/messaging/opt-outs/${id}`),
}

// =====================
// Fax API
// =====================
export const faxAPI = {
    listJobs: (params) => api.get('/fax/jobs', { params }),
    listInbox: (params) => api.get('/fax/jobs', { params: { direction: 'inbound', ...params } }),
    listSent: (params) => api.get('/fax/jobs', { params: { direction: 'outbound', ...params } }),
    // Faxes in progress: { draining, faxes: [...] }
    live: () => api.get('/fax/active'),
    get: (id, params) => api.get(`/fax/jobs/${id}`, { params }),
    // Sending is two steps: prepare (render + previews), then send.
    prepare: (formData) => api.post('/fax/prepare', formData, {
        headers: { 'Content-Type': 'multipart/form-data' }, timeout: 180000
    }),
    previewPage: (url) => api.get(url.replace(/^\/api/, ''), { responseType: 'blob' }),
    send: (data) => api.post('/fax/send', data),
    forward: (id, data) => api.post(`/fax/jobs/${id}/forward`, data),
    cancel: (id) => api.post(`/fax/jobs/${id}/cancel`),
    resend: (id) => api.post(`/fax/jobs/${id}/retry`),
    delete: (id) => api.delete(`/fax/jobs/${id}`),
    download: (id, format = 'pdf') => api.get(`/fax/jobs/${id}/download`, { params: { format }, responseType: 'blob' }),
    markRead: (id, read) => api.post(`/fax/jobs/${id}/read`, { read }),
    getStats: () => api.get('/fax/stats'),
    // Fax boxes
    listBoxes: () => api.get('/fax/boxes'),
    createBox: (data) => api.post('/fax/boxes', data),
    getBox: (id) => api.get(`/fax/boxes/${id}`),
    updateBox: (id, data) => api.put(`/fax/boxes/${id}`, data),
    deleteBox: (id) => api.delete(`/fax/boxes/${id}`),
    // Endpoints
    listEndpoints: (boxId) => api.get('/fax/endpoints', { params: boxId ? { box_id: boxId } : {} }),
    createEndpoint: (data) => api.post('/fax/endpoints', data),
    updateEndpoint: (id, data) => api.put(`/fax/endpoints/${id}`, data),
    deleteEndpoint: (id) => api.delete(`/fax/endpoints/${id}`),
    rotateEndpointSecret: (id) => api.post(`/fax/endpoints/${id}/rotate`),
    testEndpoint: (id) => api.post(`/fax/endpoints/${id}/test`),
    setNotifySender: (boxId, value) => api.put(`/fax/boxes/${boxId}/notify-sender`, { notify_sender: value }),
    // Email to fax: the box's mailbox
    getMailbox: (boxId) => api.get(`/fax/boxes/${boxId}/mailbox`),
    saveMailbox: (boxId, data) => api.put(`/fax/boxes/${boxId}/mailbox`, data),
    testMailbox: (boxId, data) => api.post(`/fax/boxes/${boxId}/mailbox/test`, data, { timeout: 90000 }),
    redeliver: (jobId) => api.post(`/fax/jobs/${jobId}/deliver`),
    // Negotiation policy
    getPolicy: () => api.get('/fax/policy'),
    createPolicyRule: (data) => api.post('/fax/policy/rules', data),
    updatePolicyRule: (id, data) => api.put(`/fax/policy/rules/${id}`, data),
    deletePolicyRule: (id) => api.delete(`/fax/policy/rules/${id}`),
    forgetPolicyNumber: (id) => api.delete(`/fax/policy/learning/${id}`),
    clearPolicyPairs: () => api.delete('/fax/policy/pairs'),
    policyDryRun: (data) => api.post('/fax/policy/dry-run', data),
}

// =====================
// Contacts API
// =====================
export const contactsAPI = {
    list: (params) => api.get('/contacts', { params }),
    get: (id) => api.get(`/contacts/${id}`),
    create: (data) => api.post('/contacts', data),
    update: (id, data) => api.put(`/contacts/${id}`, data),
    delete: (id) => api.delete(`/contacts/${id}`),
    lookup: (phone) => api.get('/contacts/lookup', { params: { phone } }),
    export: (params) => api.get('/contacts/export', { params, responseType: 'blob' }),
    checkImport: (text) => api.post('/contacts/import/check', { secret_text: text }),
    import: (text) => api.post('/contacts/import', { secret_text: text }),
    // Every contact a search finds. count is how many that was.
    deleteMatching: ({ search, count }) => api.post('/contacts/delete', { search, count }),
    // Whether desk phones show them
    phonebook: () => api.get('/contacts/phonebook'),
    setPhonebook: (on) => api.put('/contacts/phonebook', { on_phones: on }),
}

// =====================
// Paging API
// =====================
export const pagingAPI = {
    list: (params) => api.get('/page-groups', { params }),
    get: (id) => api.get(`/page-groups/${id}`),
    create: (data) => api.post('/page-groups', data),
    update: (id, data) => api.put(`/page-groups/${id}`, data),
    delete: (id) => api.delete(`/page-groups/${id}`),
}

// =====================
// Ring Groups API
// =====================
export const ringGroupsAPI = {
    list: (params) => api.get('/ring-groups', { params }),
    get: (id) => api.get(`/ring-groups/${id}`),
    create: (data) => api.post('/ring-groups', data),
    update: (id, data) => api.put(`/ring-groups/${id}`, data),
    delete: (id) => api.delete(`/ring-groups/${id}`),
}

// =====================
// Numbers/DIDs API
// =====================
export const numbersAPI = {
    list: (params) => api.get('/numbers', { params }),
    get: (id) => api.get(`/numbers/${id}`),
    create: (data) => api.post('/numbers', data),
    update: (id, data) => api.put(`/numbers/${id}`, data),
    delete: (id) => api.delete(`/numbers/${id}`),
    // Location assignment (E911)
    assignLocation: (id, data) => api.post(`/numbers/${id}/location`, data),
    unassignLocation: (id) => api.delete(`/numbers/${id}/location`),
}

// =====================
// Routing API
// =====================
export const routingAPI = {
    // The generated dial plan and, with a number, the way a call takes
    plan: (data) => api.post('/routing/plan', data),
    // Call Blocks
    listBlocks: () => api.get('/routing/blocks'),
    createBlock: (data) => api.post('/routing/blocks', data),
    importBlocks: (data) => api.post('/routing/blocks/import', data),
    updateBlock: (id, data) => api.put(`/routing/blocks/${id}`, data),
    deleteBlock: (id) => api.delete(`/routing/blocks/${id}`),
}

// =====================
// Dial Plans API
// =====================
export const routingRulesAPI = {
    list: () => api.get('/routing-rules'),
    create: (data) => api.post('/routing-rules', data),
    update: (id, data) => api.put(`/routing-rules/${id}`, data),
    setEnabled: (id, enabled) => api.put(`/routing-rules/${id}/enabled`, { enabled }),
    reorder: (ids) => api.put('/routing-rules/order', { ids }),
    delete: (id) => api.delete(`/routing-rules/${id}`),
    test: (data) => api.post('/routing-rules/test', data),
}

// Lists of numbers that routing rules match. Fetching one can take 30 s.
const numberLists = (base) => ({
    list: () => api.get(base),
    create: (data) => api.post(base, data, { timeout: 60000 }),
    update: (id, data) => api.put(`${base}/${id}`, data, { timeout: 60000 }),
    delete: (id) => api.delete(`${base}/${id}`),
    numbers: (id, q) => api.get(`${base}/${id}/numbers`, { params: q ? { q } : {} }),
    refresh: (id, accept) => api.post(`${base}/${id}/refresh`, { accept }, { timeout: 60000 }),
})
export const numberListsAPI = numberLists('/number-lists')
export const systemNumberListsAPI = numberLists('/system/number-lists')

// Trunks a tenant adds itself
export const tenantTrunksAPI = {
    list: () => api.get('/trunks'),
    create: (data) => api.post('/trunks', data),
    update: (id, data) => api.put(`/trunks/${id}`, data),
    delete: (id) => api.delete(`/trunks/${id}`),
}

export const callLimitsAPI = {
    list: () => api.get('/call-limits'),
    create: (data) => api.post('/call-limits', data),
    update: (id, data) => api.put(`/call-limits/${id}`, data),
    delete: (id) => api.delete(`/call-limits/${id}`),
    allow: (hit) => api.post(`/call-limits/hits/${hit}/allow`),
    setCountries: (countries) => api.put('/call-limits/countries', { countries }),
}

// The provider's, for its tenants
export const providerLimitsAPI = {
    list: () => api.get('/system/call-limits'),
    create: (data) => api.post('/system/call-limits', data),
    update: (id, data) => api.put(`/system/call-limits/${id}`, data),
    delete: (id) => api.delete(`/system/call-limits/${id}`),
    allow: (hit) => api.post(`/system/call-limits/hits/${hit}/allow`),
}

export const accountCodesAPI = {
    list: () => api.get('/account-codes'),
    create: (data) => api.post('/account-codes', data),
    import: (codes) => api.post('/account-codes/import', { codes }),
    update: (id, data) => api.put(`/account-codes/${id}`, data),
    delete: (id) => api.delete(`/account-codes/${id}`),
    setCheck: (data) => api.put('/account-codes/check', data),
    tryCheck: (data) => api.post('/account-codes/check/test', data),
}

export const dialPlansAPI = {
    list: (params) => api.get('/dial-plans', { params }),
    get: (id) => api.get(`/dial-plans/${id}`),
    create: (data) => api.post('/dial-plans', data),
    update: (id, data) => api.put(`/dial-plans/${id}`, data),
    delete: (id) => api.delete(`/dial-plans/${id}`),
}

// =====================
// Audio page: recordings, music on hold and system prompts. The same for a
// tenant's own and, under /system, for what every tenant shares.
// =====================
const audioCalls = (base) => {
    // Converting takes a while for a long file
    const send = (method, path, file, fields = {}) => {
        const form = new FormData()
        for (const [k, v] of Object.entries(fields)) form.append(k, v)
        form.append('file', file)
        return api[method](base + path, form, { headers: { 'Content-Type': 'multipart/form-data' }, timeout: 300000 })
    }
    const playlist = (key) => `/media/playlists/${encodeURIComponent(key)}`
    return {
        list: () => api.get(`${base}/audio-library`),
        upload: (file, fields) => send('post', '/audio-library', file, fields),
        speak: (data) => api.post(`${base}/audio-library/speak`, data),
        update: (id, data) => api.put(`${base}/audio-library/${id}`, data),
        replaceFile: (id, file) => send('put', `/audio-library/${id}/file`, file),
        remove: (id) => api.delete(`${base}/audio-library/${id}`),
        streamPath: (id) => `${base}/audio-library/${id}/stream`,
        voices: () => api.get(`${base}/audio-library/voices`),
        listen: (voice, text, speed = 1) => api.post(`${base}/audio-library/voices/listen`, { voice, text, speed }, { responseType: 'blob', timeout: 90000 }),

        phrases: () => api.get(`${base}/audio-library/phrases`),
        addPhrase: (data) => api.post(`${base}/audio-library/phrases`, data),
        updatePhrase: (id, data) => api.put(`${base}/audio-library/phrases/${id}`, data),
        removePhrase: (id) => api.delete(`${base}/audio-library/phrases/${id}`),
        listenPhrase: (pieces) => api.post(`${base}/audio-library/phrases/listen`, { pieces }, { responseType: 'blob', timeout: 90000 }),

        playlists: () => api.get(`${base}/media/playlists`),
        addPlaylist: (name) => api.post(`${base}/media/playlists`, { name }),
        renamePlaylist: (key, name) => api.put(base + playlist(key), { name }),
        removePlaylist: (key) => api.delete(base + playlist(key)),
        setDefault: (value) => api.put(`${base}/media/playlists/default`, { value }),
        addTrack: (key, file) => send('post', `${playlist(key)}/tracks`, file),
        removeTrack: (key, name) => api.delete(`${base}${playlist(key)}/tracks`, { params: { name } }),
        trackPath: (key) => `${base}${playlist(key)}/tracks/stream`,

        prompts: (pack) => api.get(`${base}/media/prompts`, { params: { pack } }),
        promptPath: `${base}/media/prompts/stream`,
        replacePrompt: (pack, path, file) => send('post', '/media/prompts', file, { pack, path }),
        restorePrompt: (pack, path) => api.delete(`${base}/media/prompts`, { params: { pack, path } }),
    }
}
export const audioAPI = audioCalls('')
export const sharedAudioAPI = audioCalls('/system')

// =====================
// Recordings API
// =====================
export const recordingsAPI = {
    list: (params) => api.get('/recordings', { params }),
    get: (id) => api.get(`/recordings/${id}`),
    delete: (id) => api.delete(`/recordings/${id}`),
    // Stream & download
    streamUrl: (id) => `/api/recordings/${id}/stream?kind=library`,
    downloadUrl: (id) => `/api/recordings/${id}/download`,
    stream: (id) => api.get(`/recordings/${id}/stream`, { params: { kind: 'library' }, responseType: 'blob' }),
    download: (id) => api.get(`/recordings/${id}/download`, { responseType: 'blob' }),
    // Notes & transcription
    updateNotes: (id, data) => api.put(`/recordings/${id}/notes`, data),
    getTranscription: (id) => api.get(`/recordings/${id}/transcription`),
    getConfig: () => api.get('/recordings/config'),
}

// Call recordings (recorded calls), as opposed to the audio library above.
// Same routes with ?kind=call, since the two tables' ids can collide.
export const callRecordingsAPI = {
    list: (params) => api.get('/recordings', { params: { ...params, kind: 'call' } }),
    get: (id) => api.get(`/recordings/${id}`, { params: { kind: 'call' } }),
    delete: (id) => api.delete(`/recordings/${id}`, { params: { kind: 'call' } }),
    streamUrl: (id) => `/api/recordings/${id}/stream?kind=call`,
    downloadUrl: (id) => `/api/recordings/${id}/download?kind=call`,
    stream: (id) => api.get(`/recordings/${id}/stream`, { params: { kind: 'call' }, responseType: 'blob' }),
    download: (id) => api.get(`/recordings/${id}/download`, { params: { kind: 'call' }, responseType: 'blob' }),
    getTranscription: (id) => api.get(`/recordings/${id}/transcription`),
    transcribe: (id) => api.post(`/recordings/${id}/transcribe`),
    summarize: (id) => api.post(`/recordings/${id}/summarize`),
}

// =====================
// Audit Logs API
// =====================
export const auditLogsAPI = {
    list: (params) => api.get('/audit-logs', { params }),
}

// =====================
// Provisioning API
// =====================
export const provisioningAPI = {
    listTemplates: (params) => api.get('/provisioning-templates', { params }),
    getTemplate: (id) => api.get(`/provisioning-templates/${id}`),
    createTemplate: (data) => api.post('/provisioning-templates', data),
    updateTemplate: (id, data) => api.put(`/provisioning-templates/${id}`, data),
    deleteTemplate: (id) => api.delete(`/provisioning-templates/${id}`),
}

// =====================
// Tenant Settings API (current tenant)
// =====================
export const tenantSettingsAPI = {
    setupChecklist: () => api.get('/tenant/setup-checklist'),
    // Get current tenant settings
    get: () => api.get('/tenant/settings'),
    update: (data) => api.put('/tenant/settings', data),
    // Issue a new provisioning secret; answers { provisioning_secret }
    regenerateProvisioningSecret: () => api.post('/tenant/provisioning-secret'),
    // Password sign-in (allowed or SSO only) and emergency access admins
    getSignInPolicy: () => api.get('/tenant/sign-in-policy'),
    updateSignInPolicy: (data) => api.put('/tenant/sign-in-policy', data),
    // Single sign-on providers
    listSSOProviders: () => api.get('/tenant/sso-providers'),
    createSSOProvider: (data) => api.post('/tenant/sso-providers', data),
    updateSSOProvider: (id, data) => api.put(`/tenant/sso-providers/${id}`, data),
    deleteSSOProvider: (id) => api.delete(`/tenant/sso-providers/${id}`),

    // Branding
    getBranding: () => api.get('/tenant/branding'),
    updateBranding: (data) => api.put('/tenant/branding', data),

    // SMTP settings
    getSmtp: () => api.get('/tenant/smtp'),
    updateSmtp: (data) => api.put('/tenant/smtp', data),
    testSmtp: () => api.post('/tenant/smtp/test'),

    // API keys for the public API (/api/v1); the token is only in the create answer
    listApiKeys: () => api.get('/tenant/api-keys'),
    createApiKey: (data) => api.post('/tenant/api-keys', data),
    updateApiKey: (id, data) => api.put(`/tenant/api-keys/${id}`, data),
    revokeApiKey: (id) => api.delete(`/tenant/api-keys/${id}`),

    // Integrations: connectors, event subscriptions, delivery log
    listConnectors: () => api.get('/tenant/integrations/connectors'),
    createConnector: (data) => api.post('/tenant/integrations/connectors', data),
    updateConnector: (id, data) => api.put(`/tenant/integrations/connectors/${id}`, data),
    deleteConnector: (id) => api.delete(`/tenant/integrations/connectors/${id}`),
    testConnector: (id, data) => api.post(`/tenant/integrations/connectors/${id}/test`, data),
    rotateConnectorSecret: (id) => api.post(`/tenant/integrations/connectors/${id}/rotate-secret`),
    listSubscriptions: () => api.get('/tenant/integrations/subscriptions'),
    createSubscription: (data) => api.post('/tenant/integrations/subscriptions', data),
    updateSubscription: (id, data) => api.put(`/tenant/integrations/subscriptions/${id}`, data),
    deleteSubscription: (id) => api.delete(`/tenant/integrations/subscriptions/${id}`),
    redeliverDead: (id) => api.post(`/tenant/integrations/subscriptions/${id}/redeliver-dead`),
    listDeliveries: (params) => api.get('/tenant/integrations/deliveries', { params }),
    getDelivery: (id) => api.get(`/tenant/integrations/deliveries/${id}`),
    redeliver: (id) => api.post(`/tenant/integrations/deliveries/${id}/redeliver`),

    // Email templates (voicemail, missed call, fax)
    listEmailTemplates: () => api.get('/tenant/email-templates'),
    updateEmailTemplate: (kind, data) => api.put(`/tenant/email-templates/${kind}`, data),
    resetEmailTemplate: (kind) => api.delete(`/tenant/email-templates/${kind}`),
    testEmailTemplate: (kind, data) => api.post(`/tenant/email-templates/${kind}/test`, data),

    // Messaging (SMS/MMS)
    getMessaging: () => api.get('/tenant/messaging'),
    updateMessaging: (data) => api.put('/tenant/messaging', data),

    // Capability modules (voicemail, ...). enabled: true/false overrides,
    // null returns to the plan/default.
    listModules: () => api.get('/tenant/modules'),
    setModule: (key, enabled) => api.put(`/tenant/modules/${key}`, { enabled }),
    // Inherited settings (voicemail, call handling): each with its value,
    // source and lock. value null returns to inheriting.
    listSettingValues: () => api.get('/tenant/settings/values'),
    // The tenant's own AI providers (bring your own key).
    aiUsage: () => api.get('/tenant/ai-usage'),
    listSpeechProfiles: () => api.get('/tenant/speech-profiles'),
    createSpeechProfile: (data) => api.post('/tenant/speech-profiles', data),
    updateSpeechProfile: (id, data) => api.put(`/tenant/speech-profiles/${id}`, data),
    deleteSpeechProfile: (id) => api.delete(`/tenant/speech-profiles/${id}`),
    makeDefaultSpeechProfile: (id) => api.post(`/tenant/speech-profiles/${id}/default`),
    useSystemSpeechProfile: () => api.delete('/tenant/speech-profiles/default'),
    testSpeechProfile: (id) => api.post(`/tenant/speech-profiles/${id}/test`),
    speechProfileVoices: (id) => api.get(`/tenant/speech-profiles/${id}/voices`),
    speakSpeechProfile: (id, data) => api.post(`/tenant/speech-profiles/${id}/speak`, data || {}, { responseType: 'blob' }),
    listLLMProfiles: () => api.get('/tenant/llm-profiles'),
    createLLMProfile: (data) => api.post('/tenant/llm-profiles', data),
    updateLLMProfile: (id, data) => api.put(`/tenant/llm-profiles/${id}`, data),
    deleteLLMProfile: (id) => api.delete(`/tenant/llm-profiles/${id}`),
    makeDefaultLLMProfile: (id) => api.post(`/tenant/llm-profiles/${id}/default`),
    useSystemLLMProfile: () => api.delete('/tenant/llm-profiles/default'),
    testLLMProfile: (id) => api.post(`/tenant/llm-profiles/${id}/test`),
    // AI summary templates: what this tenant adds to the built-in ones.
    listSummaryTemplates: () => api.get('/tenant/summary-templates'),
    saveSummaryTemplate: (kind, body) => api.put(`/tenant/summary-templates/${kind}`, body),
    resetSummaryTemplate: (kind) => api.delete(`/tenant/summary-templates/${kind}`),
    previewSummaryTemplate: (kind, body) => api.post(`/tenant/summary-templates/${kind}/preview`, body),
    setSettingValue: (module, key, value, locked = false) =>
      api.put(`/tenant/settings/values/${module}/${key}`, { value, locked }),
    // One extension's view: its own values (extension and mailbox) over the tenant's.
    extensionSettings: (extension) => api.get('/tenant/settings/extension', { params: { extension } }),
    // Plan limits with current counts: [{ resource, label, used, limit }], limit -1 = unlimited
    usage: () => api.get('/usage'),


    // Locations
    listLocations: () => api.get('/tenant/locations'),
    getLocation: (id) => api.get(`/tenant/locations/${id}`),
    createLocation: (data) => api.post('/tenant/locations', data),
    updateLocation: (id, data) => api.put(`/tenant/locations/${id}`, data),
    deleteLocation: (id) => api.delete(`/tenant/locations/${id}`),
}

// =====================
// System Admin API
// =====================
export const systemAPI = {
    // The system's single sign-on provider, for system admins
    listSSOProviders: () => api.get('/system/sso-providers'),
    createSSOProvider: (data) => api.post('/system/sso-providers', data),
    updateSSOProvider: (id, data) => api.put(`/system/sso-providers/${id}`, data),
    deleteSSOProvider: (id) => api.delete(`/system/sso-providers/${id}`),
    // Tenants
    listTenants: (params) => api.get('/system/tenants', { params }),
    getTenant: (id) => api.get(`/system/tenants/${id}`),
    createTenant: (data) => api.post('/system/tenants', data),
    // New-tenant wizard: dryRun checks the spec and returns the plan
    setupTenant: (spec, dryRun = false, server = '') => api.post('/system/tenants/setup', spec, { params: { dry_run: dryRun || undefined, server: server || undefined } }),
    updateTenant: (id, data) => api.put(`/system/tenants/${id}`, data),
    getTenantModules: (id) => api.get(`/system/tenants/${id}/modules`),
    setTenantModule: (id, key, enabled) => api.put(`/system/tenants/${id}/modules/${key}`, { enabled }),
    getTenantRouting: (id) => api.get(`/system/tenants/${id}/routing`),
    setTenantRouting: (id, data) => api.put(`/system/tenants/${id}/routing`, data),
    deleteTenant: (id) => api.delete(`/system/tenants/${id}`, { timeout: 600000 }),
    // To another server, when several share the load
    getTenantMove: (id) => api.get(`/system/tenants/${id}/move`),
    previewTenantMove: (id) => api.get(`/system/tenants/${id}/move/preview`, { timeout: 120000 }),
    moveTenant: (id, server, how) => api.post(`/system/tenants/${id}/move`, how, { params: { server } }),
    cancelTenantMove: (id) => api.delete(`/system/tenants/${id}/move`),
    moveServersTenants: (from, server, how) => api.post(`/system/servers/${encodeURIComponent(from)}/move-tenants`, how, { params: { server } }),
    previewTenantDeletion: (id) => api.get(`/system/tenants/${id}/deletion-preview`, { timeout: 120000 }),

    // System Numbers (centralized pool)
    listSystemNumbers: (params) => api.get('/system/numbers', { params }),
    createSystemNumber: (data) => api.post('/system/numbers', data),
    getSystemNumber: (id) => api.get(`/system/numbers/${id}`),
    updateSystemNumber: (id, data) => api.put(`/system/numbers/${id}`, data),
    deleteSystemNumber: (id) => api.delete(`/system/numbers/${id}`),
    assignNumber: (id, data) => api.post(`/system/numbers/${id}/assign`, data),
    unassignNumber: (id) => api.post(`/system/numbers/${id}/unassign`),

    // Number Groups (outbound routing groups)
    listNumberGroups: (params) => api.get('/system/number-groups', { params }),
    createNumberGroup: (data) => api.post('/system/number-groups', data),
    getNumberGroup: (id) => api.get(`/system/number-groups/${id}`),
    updateNumberGroup: (id, data) => api.put(`/system/number-groups/${id}`, data),
    deleteNumberGroup: (id) => api.delete(`/system/number-groups/${id}`),
    reorderGroupGateways: (id, data) => api.post(`/system/number-groups/${id}/reorder-gateways`, data),
    // Number Group Routing Rules
    listRoutingRules: (groupId) => api.get(`/system/number-groups/${groupId}/routing-rules`),
    createRoutingRule: (groupId, data) => api.post(`/system/number-groups/${groupId}/routing-rules`, data),
    updateRoutingRule: (groupId, ruleId, data) => api.put(`/system/number-groups/${groupId}/routing-rules/${ruleId}`, data),
    deleteRoutingRule: (groupId, ruleId) => api.delete(`/system/number-groups/${groupId}/routing-rules/${ruleId}`),
    reorderRoutingRules: (groupId, data) => api.post(`/system/number-groups/${groupId}/routing-rules/reorder`, data),

    // Tenant Profiles
    listProfiles: () => api.get('/system/tenant-profiles'),
    getProfile: (id) => api.get(`/system/tenant-profiles/${id}`),
    createProfile: (data) => api.post('/system/tenant-profiles', data),
    updateProfile: (id, data) => api.put(`/system/tenant-profiles/${id}`, data),
    deleteProfile: (id) => api.delete(`/system/tenant-profiles/${id}`),
    getProfileModules: (id) => api.get(`/system/tenant-profiles/${id}/modules`),
    setProfileModule: (id, key, enabled) => api.put(`/system/tenant-profiles/${id}/modules/${key}`, { enabled }),
    getProfileSettings: (id) => api.get(`/system/tenant-profiles/${id}/settings`),
    setProfileSetting: (id, module, key, value, locked = false) =>
      api.put(`/system/tenant-profiles/${id}/settings/${module}/${key}`, { value, locked }),

    // Gateways
    listGateways: () => api.get('/system/gateways'),
    getGateway: (id) => api.get(`/system/gateways/${id}`),
    // Carrier (outbound) routes: numbers -> gateway, with a call class
    // Numbers blocked for every tenant
    listBlocks: () => api.get('/system/call-blocks'),
    createBlock: (data) => api.post('/system/call-blocks', data),
    importBlocks: (data) => api.post('/system/call-blocks/import', data),
    updateBlock: (id, data) => api.put(`/system/call-blocks/${id}`, data),
    deleteBlock: (id) => api.delete(`/system/call-blocks/${id}`),
    // Countries tenants can be in, and emergency numbers added to them
    listCountries: () => api.get('/system/countries'),
    createCountry: (data) => api.post('/system/countries', data),
    updateCountry: (code, data) => api.put(`/system/countries/${code}`, data),
    deleteCountry: (code) => api.delete(`/system/countries/${code}`),
    // Trunks for emergency numbers, and where each tenant's calls would go
    listEmergencyRoutes: () => api.get('/system/emergency-routes'),
    checkEmergencyRoutes: () => api.get('/system/emergency-routes/check'),
    createEmergencyRoute: (data) => api.post('/system/emergency-routes', data),
    updateEmergencyRoute: (id, data) => api.put(`/system/emergency-routes/${id}`, data),
    deleteEmergencyRoute: (id) => api.delete(`/system/emergency-routes/${id}`),
    listOutboundRoutes: () => api.get('/system/outbound-routes'),
    addUsualRoutes: (data) => api.post('/system/outbound-routes/usual', data), // {country, gateway_id}
    createOutboundRoute: (data) => api.post('/system/outbound-routes', data),
    updateOutboundRoute: (id, data) => api.put(`/system/outbound-routes/${id}`, data),
    deleteOutboundRoute: (id) => api.delete(`/system/outbound-routes/${id}`),
    createGateway: (data) => api.post('/system/gateways', data),
    updateGateway: (id, data) => api.put(`/system/gateways/${id}`, data),
    deleteGateway: (id) => api.delete(`/system/gateways/${id}`),
    getGatewayStatus: () => api.get('/system/gateways/status'),
    restartGateway: (id) => api.post(`/system/gateways/${id}/restart`),

    // SIP Profiles
    listSIPProfiles: () => api.get('/system/sip-profiles'),
    getSIPProfile: (id) => api.get(`/system/sip-profiles/${id}`),
    createSIPProfile: (data) => api.post('/system/sip-profiles', data),
    updateSIPProfile: (id, data) => api.put(`/system/sip-profiles/${id}`, data),
    deleteSIPProfile: (id) => api.delete(`/system/sip-profiles/${id}`),
    syncSIPProfiles: (server) => api.post('/system/sip-profiles/sync', null, { params: { server } }), // Import from disk

    // Sofia Control (live FreeSWITCH commands)
    getSofiaStatus: (server) => api.get('/system/sofia/status', { params: { server } }),
    getSofiaProfileStatus: (name) => api.get(`/system/sofia/profiles/${name}/status`),
    getSofiaProfileRegistrations: (name, server) => api.get(`/system/sofia/profiles/${name}/registrations`, { params: { server } }),
    getSofiaProfileGateways: (name) => api.get(`/system/sofia/profiles/${name}/gateways`),
    // The API requires confirm=true: a restart drops the profile's calls
    // Waits for the profile to stop and start again: up to about a minute
    restartSofiaProfile: (name, server) => api.post(`/system/sofia/profiles/${encodeURIComponent(name)}/restart?confirm=true`, null, { params: { server }, timeout: 90000 }),
    startSofiaProfile: (name, server) => api.post(`/system/sofia/profiles/${name}/start`, null, { params: { server } }),
    stopSofiaProfile: (name, server) => api.post(`/system/sofia/profiles/${name}/stop`, null, { params: { server } }),
    reloadSofiaXML: (server) => api.post('/system/sofia/reload-xml', null, { params: { server } }),

    // Speech providers (transcription)
    aiUsage: (month) => api.get('/system/ai-usage', { params: month ? { month } : {} }),
    listSpeechProfiles: () => api.get('/system/speech-profiles'),
    createSpeechProfile: (data) => api.post('/system/speech-profiles', data),
    updateSpeechProfile: (id, data) => api.put(`/system/speech-profiles/${id}`, data),
    deleteSpeechProfile: (id) => api.delete(`/system/speech-profiles/${id}`),
    makeDefaultSpeechProfile: (id) => api.post(`/system/speech-profiles/${id}/default`),
    testSpeechProfile: (id) => api.post(`/system/speech-profiles/${id}/test`),
    speechProfileVoices: (id) => api.get(`/system/speech-profiles/${id}/voices`),
    speakSpeechProfile: (id, data) => api.post(`/system/speech-profiles/${id}/speak`, data || {}, { responseType: 'blob' }),
    listLLMProfiles: () => api.get('/system/llm-profiles'),
    listSummaryTemplates: () => api.get('/system/summary-templates'),
    saveSummaryTemplate: (kind, body) => api.put(`/system/summary-templates/${kind}`, body),
    resetSummaryTemplate: (kind) => api.delete(`/system/summary-templates/${kind}`),
    previewSummaryTemplate: (kind, body) => api.post(`/system/summary-templates/${kind}/preview`, body),
    createLLMProfile: (data) => api.post('/system/llm-profiles', data),
    updateLLMProfile: (id, data) => api.put(`/system/llm-profiles/${id}`, data),
    deleteLLMProfile: (id) => api.delete(`/system/llm-profiles/${id}`),
    makeDefaultLLMProfile: (id) => api.post(`/system/llm-profiles/${id}/default`),
    testLLMProfile: (id) => api.post(`/system/llm-profiles/${id}/test`),

    // Messaging Providers
    listMessagingProviders: () => api.get('/system/messaging-providers'),
    getMessagingProvider: (id) => api.get(`/system/messaging-providers/${id}`),
    createMessagingProvider: (data) => api.post('/system/messaging-providers', data),
    updateMessagingProvider: (id, data) => api.put(`/system/messaging-providers/${id}`, data),
    deleteMessagingProvider: (id) => api.delete(`/system/messaging-providers/${id}`),
    makeDefaultMessagingProvider: (id) => api.post(`/system/messaging-providers/${id}/default`),
    messagingProviderRequests: (id, params) => api.get(`/system/messaging-providers/${id}/requests`, { params }),

    // Messaging Numbers
    listMessagingNumbers: (params) => api.get('/system/messaging-numbers', { params }),
    createMessagingNumber: (data) => api.post('/system/messaging-numbers', data),
    updateMessagingNumber: (id, data) => api.put(`/system/messaging-numbers/${id}`, data),
    deleteMessagingNumber: (id) => api.delete(`/system/messaging-numbers/${id}`),

    // Global Dial Plans
    listDialplans: () => api.get('/system/dialplans'),
    getDialplan: (id) => api.get(`/system/dialplans/${id}`),
    createDialplan: (data) => api.post('/system/dialplans', data),
    updateDialplan: (id, data) => api.put(`/system/dialplans/${id}`, data),
    deleteDialplan: (id) => api.delete(`/system/dialplans/${id}`),
    reorderDialplans: (ids) => api.put('/system/dialplans/order', { ids }),

    // Access Control Lists (ACLs)
    listACLs: () => api.get('/system/acls'),
    getACL: (id) => api.get(`/system/acls/${id}`),
    createACL: (data) => api.post('/system/acls', data),
    updateACL: (id, data) => api.put(`/system/acls/${id}`, data),
    deleteACL: (id) => api.delete(`/system/acls/${id}`),
    // ACL Nodes
    createACLNode: (aclId, data) => api.post(`/system/acls/${aclId}/nodes`, data),
    updateACLNode: (aclId, nodeId, data) => api.put(`/system/acls/${aclId}/nodes/${nodeId}`, data),
    deleteACLNode: (aclId, nodeId) => api.delete(`/system/acls/${aclId}/nodes/${nodeId}`),

    // Settings
    // The email server (its password is never sent back)
    getEmail: () => api.get('/system/email'),
    updateEmail: (data) => api.put('/system/email', data),
    testEmail: () => api.post('/system/email/test'),
    // Inherited settings: system-wide values (null = built-in default)
    getSettingValues: () => api.get('/system/settings/values'),
    // System-wide email templates (tenants inherit them)
    listEmailTemplates: () => api.get('/system/email-templates'),
    updateEmailTemplate: (kind, data) => api.put(`/system/email-templates/${kind}`, data),
    resetEmailTemplate: (kind) => api.delete(`/system/email-templates/${kind}`),
    testEmailTemplate: (kind, data) => api.post(`/system/email-templates/${kind}/test`, data),
    setSettingValue: (module, key, value, locked = false) =>
      api.put(`/system/settings/values/${module}/${key}`, { value, locked }),
    testTts: (data) => api.post('/system/tts/test', data),

    // Status
    // With several servers, server says whose; without it, the one asked.
    getStatus: (server) => api.get('/system/status', { params: { server } }),
    getStats: (server) => api.get('/system/stats', { params: { server } }),
    listServers: () => api.get('/system/servers'),
    forgetServer: (name) => api.delete(`/system/servers/${encodeURIComponent(name)}`),
    getLogs: (params) => api.get('/system/logs', { params }),

    // Security - Banned IPs
    getSecurityStatus: (server) => api.get('/system/security/status', { params: { server } }),
    listBannedIPs: (params) => api.get('/system/security/banned-ips', { params }),

    // System backups
    listBackups: () => api.get('/system/backups'),
    runBackup: () => api.post('/system/backups'),
    updateBackupSettings: (data) => api.put('/system/backups/settings', data),
    backupDownloadLink: (id) => api.post(`/system/backups/${id}/link`),
    deleteBackup: (id) => api.delete(`/system/backups/${id}`),
    testBackupOffsite: (data) => api.post('/system/backups/offsite/test', data),
    uploadBackup: (id) => api.post(`/system/backups/${id}/upload`),
    listTenantExports: (tenantId) => api.get(`/system/tenants/${tenantId}/exports`),
    exportTenant: (tenantId, data) => api.post(`/system/tenants/${tenantId}/exports`, data),
    tenantExportLink: (id) => api.post(`/system/tenant-exports/${id}/link`),
    deleteTenantExport: (id) => api.delete(`/system/tenant-exports/${id}`),
    newTenantImport: (size) => api.post('/system/tenant-imports', { size }),
    uploadTenantImport: (id, offset, blob) => api.put(`/system/tenant-imports/${id}/upload`, blob, {
      params: { offset }, headers: { 'Content-Type': 'application/octet-stream' }, timeout: 300000,
    }),
    previewTenantImport: (id, passphrase) => api.post(`/system/tenant-imports/${id}/preview`, { passphrase }, { timeout: 600000 }),
    runTenantImport: (id, passphrase) => api.post(`/system/tenant-imports/${id}/import`, { passphrase }),
    getTenantImport: (id) => api.get(`/system/tenant-imports/${id}`),
    deleteTenantImport: (id) => api.delete(`/system/tenant-imports/${id}`),
    banIP: (data) => api.post('/system/security/banned-ips', data),
    unbanIP: (ip) => api.delete(`/system/security/banned-ips/${encodeURIComponent(ip)}`),

    // Device Templates (system-level master templates)
    listDeviceTemplates: (params) => api.get('/system/device-templates', { params }),
    getDeviceTemplate: (id) => api.get(`/system/device-templates/${id}`),
    createDeviceTemplate: (data) => api.post('/system/device-templates', data),
    updateDeviceTemplate: (id, data) => api.put(`/system/device-templates/${id}`, data),
    deleteDeviceTemplate: (id) => api.delete(`/system/device-templates/${id}`),
    diffDeviceTemplate: (id, against = 'original', context = 3) => api.get(`/system/device-templates/${id}/diff`, {
        params: { against, context },
    }),

    // Device Manufacturers (configurable groupings)
    listDeviceManufacturers: () => api.get('/system/device-manufacturers'),
    createDeviceManufacturer: (data) => api.post('/system/device-manufacturers', data),
    updateDeviceManufacturer: (id, data) => api.put(`/system/device-manufacturers/${id}`, data),
    deleteDeviceManufacturer: (id) => api.delete(`/system/device-manufacturers/${id}`),

    // Firmware Management
    listFirmware: (params) => api.get('/system/firmware', { params }),
    getFirmware: (id) => api.get(`/system/firmware/${id}`),
    createFirmware: (data) => api.post('/system/firmware', data),
    updateFirmware: (id, data) => api.put(`/system/firmware/${id}`, data),
    deleteFirmware: (id) => api.delete(`/system/firmware/${id}`),
    uploadFirmwarePiece: (id, offset, blob) => api.put(`/system/firmware/${id}/upload`, blob, {
      params: { offset }, headers: { 'Content-Type': 'application/octet-stream' }, timeout: 300000,
    }),
    setFirmwareInUse: (id, inUse) => api.post(`/system/firmware/${id}/set-default`, { in_use: inUse }),
    tellFirmwarePhones: (id) => api.post(`/system/firmware/${id}/tell`),
    tryFirmware: (id, deviceId) => api.post(`/system/firmware/${id}/phones/${deviceId}`),
    untryFirmware: (id, deviceId) => api.delete(`/system/firmware/${id}/phones/${deviceId}`),

    // FreeSWITCH Config Files (for Config Inspector)
    listConfigFiles: (path = '', server) => api.get('/system/config/files', { params: { path, server } }),
    readConfigFile: (path, server) => api.get('/system/config/file', { params: { path, server } }),

}

// =====================
// Users API
// =====================
export const usersAPI = {
    list: (params) => api.get('/users', { params }),
    get: (id) => api.get(`/users/${id}`),
    create: (data) => api.post('/users', data),
    update: (id, data) => api.put(`/users/${id}`, data),
    delete: (id) => api.delete(`/users/${id}`),
    endSessions: (id) => api.post(`/users/${id}/sessions/end`),
    resetTwoStep: (id) => api.post(`/users/${id}/mfa/reset`),
}

// =====================
// Tenant Media API
// =====================
export const tenantMediaAPI = {
    listSounds: () => api.get('/media/sounds'),
    holdMusicChoices: () => api.get('/media/music/streams'),
}

// =====================
// User Portal API
// =====================
export const userPortalAPI = {
    getDevices: () => api.get('/user/devices'),
    getCallHistory: (params) => api.get('/user/call-history', { params }),
    getVoicemail: () => api.get('/user/voicemail'),
    getSettings: () => api.get('/user/settings'),
    updateSettings: (data) => api.put('/user/settings', data),
}

// =====================
// Extension Portal API (extension-scoped, preferred for web client / extension panel)
// =====================
// A portal user's own call handling, called the way the admin's is. The
// server knows whose it is; the owner's id isn't used.
export const portalCallHandlingAPI = {
    getCallHandling: () => api.get('/extension/portal/call-handling'),
    update: (_, data) => api.put('/extension/portal/call-handling', data),
    getCallChoices: () => api.get('/extension/portal/call-handling/choices'),
    tryCallHandling: (_, call) => api.post('/extension/portal/call-handling/try', call),
    createCallRule: (_, data) => api.post('/extension/portal/call-rules', data),
    updateCallRule: (_, id, data) => api.put(`/extension/portal/call-rules/${id}`, data),
    deleteCallRule: (_, id) => api.delete(`/extension/portal/call-rules/${id}`),
    reorderCallRules: (_, ids) => api.post('/extension/portal/call-rules/reorder', { rule_ids: ids }),
}

export const extensionPortalAPI = {
    getDevices: () => api.get('/extension/portal/devices'),
    getCallHistory: (params) => api.get('/extension/portal/call-history', { params }),
    getCallResults: () => api.get('/extension/portal/call-results'),
    // The softphone's own call, and a pass to write its note once it's over
    getCallNote: (sipCallId) => api.get('/extension/portal/call-note', { params: { sip_call_id: sipCallId } }),
    saveCallNote: (uuid, note) => api.put(`/extension/portal/call-note/${uuid}`, note),
    getVoicemail: () => api.get('/extension/portal/voicemail'),
    // How many texts and voicemails are unread: { messages, voicemail }
    getUnread: () => api.get('/extension/portal/unread'),
    getDestinations: () => api.get('/extension/portal/destinations'),
    getSettings: () => api.get('/extension/portal/settings'),
    updateSettings: (data) => api.put('/extension/portal/settings', data),
    changePassword: (current, newPass) => api.put('/extension/portal/password', { current_password: current, new_password: newPass }),
    // The extension's own contacts (editable) and the company's shared ones
    getContacts: (params) => api.get('/extension/portal/contacts', { params }),
    // Who has a number: { name }, "" for nobody
    lookupContact: (phone) => api.get('/extension/portal/contacts/lookup', { params: { phone } }),
    // Names and numbers of the company's extensions, queues and ring groups
    getDirectory: () => api.get('/extension/portal/directory'),
    // How they are now, by extension number: { presence, note }
    getDirectoryStatus: () => api.get('/extension/portal/directory/status'),
    // One's own status: { state, note, until, saved }
    getStatus: () => api.get('/extension/portal/status'),
    setStatus: (data) => api.put('/extension/portal/status', data),
    saveStatuses: (saved) => api.put('/extension/portal/status/saved', { saved }),
    createContact: (data) => api.post('/extension/portal/contacts', data),
    updateContact: (id, data) => api.put(`/extension/portal/contacts/${id}`, data),
    deleteContact: (id) => api.delete(`/extension/portal/contacts/${id}`),
    getWebRTCConfig: () => api.get('/extension/portal/webrtc-config'),
    // Ringing while the app is closed. user is the softphone's SIP sign-in.
    getPushKey: () => api.get('/extension/portal/push'),
    subscribePush: (user, subscription) => api.put(`/extension/portal/push/${encodeURIComponent(user)}`, subscription),
    unsubscribePush: (user) => api.delete(`/extension/portal/push/${encodeURIComponent(user)}`),
}

// =====================
// Reports & Analytics API
// =====================
export const reportsAPI = {
    callVolume: (params) => api.get('/reports/call-volume', { params }),
    callResults: (params) => api.get('/reports/call-results', { params }),
    agentPerformance: (params) => api.get('/reports/agent-performance', { params }),
    // callers of the queues: ?by=queue|day|hour, ?queue=<id>, ?within=<seconds>
    queues: (params) => api.get('/reports/queues', { params }),
    extensionUsage: (params) => api.get('/reports/extension-usage', { params }),
    kpi: (params) => api.get('/reports/kpi', { params }),
    numberUsage: (params) => api.get('/reports/number-usage', { params }),
    // MOS, loss and post-dial delay, grouped by day, extension, gateway,
    // codec or remote_ip
    callQuality: (params) => api.get('/reports/call-quality', { params }),
    export: (params) => api.get('/reports/export', { params, responseType: 'blob' }),
}

// =====================
// Call Broadcast API
// =====================
export const broadcastAPI = {
    list: (params) => api.get('/broadcast', { params }),
    get: (id) => api.get(`/broadcast/${id}`),
    create: (data) => api.post('/broadcast', data),
    update: (id, data) => api.put(`/broadcast/${id}`, data),
    delete: (id) => api.delete(`/broadcast/${id}`),
    start: (id, at) => api.post(`/broadcast/${id}/start`, at ? { at } : {}), // at: a time on the tenant's clock
    stop: (id) => api.post(`/broadcast/${id}/stop`),
    recipients: (id, params) => api.get(`/broadcast/${id}/recipients`, { params }),
    listOptOuts: () => api.get('/broadcast/opt-outs'),
    addOptOuts: (numbers) => api.post('/broadcast/opt-outs', { numbers }),
    removeOptOut: (id) => api.delete(`/broadcast/opt-outs/${id}`),
}

// =====================
// Operator Panel API
// =====================
export const dashboardAPI = {
    get: () => api.get('/dashboard'),
}

export const operatorPanelAPI = {
    getData: () => api.get('/operator-panel'),
}

// =====================
// Live Operations API
// =====================
export const liveAPI = {
    // Your own softphone's call, by its SIP Call-ID.
    startRecording: (sipCallId) => api.post('/live/recording/start', { sip_call_id: sipCallId }),
    stopRecording: (sipCallId) => api.post('/live/recording/stop', { sip_call_id: sipCallId }),
    getCaptions: (sipCallId) => api.get('/live/captions', { params: { sip_call_id: sipCallId } }),
    startCaptions: (sipCallId) => api.post('/live/captions/start', { sip_call_id: sipCallId }),
    stopCaptions: (sipCallId) => api.post('/live/captions/stop', { sip_call_id: sipCallId }),
    getActiveCalls: () => api.get('/live/calls'),
    hangupCall: (uuid) => api.post(`/live/calls/${uuid}/hangup`),
    // The operator panel's: uuid is the leg of the person it's about.
    transferCall: (uuid, to, anyway) => api.post(`/live/calls/${uuid}/transfer`, { to, anyway }),
    parkCall: (uuid) => api.post(`/live/calls/${uuid}/park`),
    getListeners: () => api.get('/live/listeners'),
    listenToCall: (uuid, mode, from) => api.post(`/live/calls/${uuid}/listen`, { mode, from }),
    startCallRecording: (uuid) => api.post('/live/recording/start', { uuid }),
    stopCallRecording: (uuid) => api.post('/live/recording/stop', { uuid }),
    originate: (fromExtension, toNumber) => api.post('/live/originate', { from_extension: fromExtension, to_number: toNumber }),
    getQueueStats: () => api.get('/live/queue-stats'),
    // Live transcription: the tenant's mode and each call's stream
    getTranscriptions: () => api.get('/live/transcriptions'),
    startTranscription: (uuid) => api.post(`/live/calls/${uuid}/transcription`),
    stopTranscription: (uuid) => api.delete(`/live/calls/${uuid}/transcription`),
}

// =====================
// Wake Up Calls API
// =====================
export const wakeupCallsAPI = {
    list: (params) => api.get('/wakeup-calls', { params }),
    get: (id) => api.get(`/wakeup-calls/${id}`),
    create: (data) => api.post('/wakeup-calls', data),
    update: (id, data) => api.put(`/wakeup-calls/${id}`, data),
    delete: (id) => api.delete(`/wakeup-calls/${id}`),
    cancel: (id) => api.post(`/wakeup-calls/${id}/cancel`),
}

// =====================
// E911 Location API
// =====================
export const locationAPI = {
    list: () => api.get('/tenant/locations'),
    get: (id) => api.get(`/tenant/locations/${id}`),
    create: (data) => api.post('/tenant/locations', data),
    update: (id, data) => api.put(`/tenant/locations/${id}`, data),
    delete: (id) => api.delete(`/tenant/locations/${id}`),
}

// The tenant's offices. get(0) is a new one, with the settings it would get.
export const sitesAPI = {
    list: () => api.get('/tenant/sites'),
    get: (id) => api.get(`/tenant/sites/${id}`),
    create: (data) => api.post('/tenant/sites', data),
    update: (id, data) => api.put(`/tenant/sites/${id}`, data),
    delete: (id) => api.delete(`/tenant/sites/${id}`),
}

// The bell's alerts: the system's own on system pages, else the tenant's.
export const bellAPI = {
    list: (system) => api.get(system ? '/system/bell' : '/bell'),
    seen: (system, at) => api.put(system ? '/system/bell/seen' : '/bell/seen', { at }),
}

// Who is told when someone dials an emergency number, and the calls made.
export const emergencyAPI = {
    getAlerts: () => api.get('/tenant/emergency-alerts'),
    updateAlerts: (data) => api.put('/tenant/emergency-alerts', data),
    testAlerts: () => api.post('/tenant/emergency-alerts/test'),
    calls: () => api.get('/tenant/emergency-calls'),
    routing: () => api.get('/tenant/emergency-routing'),
}

// =====================
// User Greetings API (User Portal - voicemail)
// =====================
export const userGreetingsAPI = {
    list: () => api.get('/user/greetings'),
    voices: () => api.get('/greetings/voices'),
    listen: (voice, text, speed = 1) => api.post('/user/greetings/listen', { voice, text, speed }, { responseType: 'blob', timeout: 90000 }),
    create: (data) => api.post('/user/greetings', data, { timeout: 180000 }),
    update: (id, data) => api.put(`/user/greetings/${id}`, data, { timeout: 180000 }),
    delete: (id) => api.delete(`/user/greetings/${id}`),
    activate: (id) => api.post(`/user/greetings/${id}/activate`),
    streamUrl: (id) => `/api/user/greetings/${id}/stream`,
}

// =====================
// Chat API
// =====================
export const chatAPI = {
    // Threads
    listThreads: (params) => api.get('/chat/threads', { params }),
    getThread: (id) => api.get(`/chat/threads/${id}`),
    createThread: (data) => api.post('/chat/threads', data),
    // Messages
    sendMessage: (threadId, data) => api.post(`/chat/threads/${threadId}/messages`, data),
    // Rooms
    listRooms: (params) => api.get('/chat/rooms', { params }),
    createRoom: (data) => api.post('/chat/rooms', data),
    joinRoom: (id, data) => api.post(`/chat/rooms/${id}/join`, data),
    // Queues
    listQueues: (params) => api.get('/chat/queues', { params }),
    createQueue: (data) => api.post('/chat/queues', data),
}
