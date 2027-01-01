import { reactive, readonly } from 'vue'
import { authAPI, systemAPI } from './api'
import { getTenantId, setTenant, forgetTenant } from './tenantContext'
import { forgetLocale } from './locale'
import { forgetClosedCalls } from './push'

// Auth state
const state = reactive({
    user: JSON.parse(localStorage.getItem('user') || 'null'),
    token: localStorage.getItem('token') || null,
    isAuthenticated: !!localStorage.getItem('token'),
    currentTenantId: getTenantId(),
    sipCredentials: JSON.parse(localStorage.getItem('sipCredentials') || 'null'),
    tenants: [],
    isLoading: false,
    error: null,
})

// Computed permissions
const permissions = {
    isSystemAdmin: () => state.user?.role === 'system_admin',
    isTenantAdmin: () => ['system_admin', 'tenant_admin'].includes(state.user?.role),
    isUser: () => !!state.user,
    canManageExtensions: () => permissions.isTenantAdmin(),
    canManageDevices: () => permissions.isTenantAdmin(),
    canManageQueues: () => permissions.isTenantAdmin(),
    canManageIVR: () => permissions.isTenantAdmin(),
    canManageConferences: () => permissions.isTenantAdmin(),
    canViewCDR: () => permissions.isTenantAdmin(),
    canManageUsers: () => permissions.isTenantAdmin(),
    canManageTenants: () => permissions.isSystemAdmin(),
    canManageGateways: () => permissions.isSystemAdmin(),
    canViewSystemSettings: () => permissions.isSystemAdmin(),
}

// Actions

// finishExtensionSignIn stores a portal sign-in and its SIP credentials.
function finishExtensionSignIn(data) {
    const { token, extension, sip_user, sip_password, sip_domain } = data

    // Store as a user-like object for compatibility
    const user = {
        id: extension.id,
        uuid: extension.uuid,
        username: extension.extension,
        name: extension.caller_id || '',
        extension: extension.extension,
        tenant_id: extension.tenant_id,
        role: 'user',
        caller_id: extension.caller_id,
        two_step_setup_required: !!data.two_step_setup_required,
    }

    setAuth(token, user)

    // Store SIP credentials for WebRTC
    const sipCreds = { sip_user, sip_password, sip_domain }
    state.sipCredentials = sipCreds
    localStorage.setItem('sipCredentials', JSON.stringify(sipCreds))
    return { success: true, user }
}

function finishUserSignIn(data) {
    const user = { ...data.user, two_step_setup_required: !!data.two_step_setup_required }
    setAuth(data.token, user)
    return { success: true, user }
}

// A correct password for an account with two-step sign-in on returns a
// challenge: the page then asks for a code and calls verifyMfa.
function secondStep(data, kind) {
    return { success: false, mfaRequired: true, challenge: data.challenge, kind }
}

async function signIn(request, finish, kind) {
    state.isLoading = true
    state.error = null
    try {
        const response = await request()
        if (response.data?.mfa_required) return secondStep(response.data, kind)
        return finish(response.data)
    } catch (error) {
        state.error = error.message || 'Login failed'
        return { success: false, error: state.error }
    } finally {
        state.isLoading = false
    }
}

// login signs in an extension. The tenant comes from the extension's full
// address (1001@example.com, read by the server), else the domain given,
// else the portal's own address.
function login(username, password, domain) {
    domain = domain || window.location.hostname
    return signIn(() => authAPI.extensionLogin(username, password, domain), finishExtensionSignIn, 'extension')
}

function adminLogin(username, password) {
    const domain = window.location.hostname
    return signIn(() => authAPI.adminLogin(username, password, domain), finishUserSignIn, 'user')
}

// ssoSignIn finishes a single sign-on: the callback's one-time code for the
// session (or, for an account with two-step sign-in, a challenge).
function ssoSignIn(code) {
    return signIn(() => authAPI.ssoExchange(code), finishUserSignIn, 'user')
}

// verifyMfa is the second step: a code from the app or a recovery code.
function verifyMfa(challenge, code, kind) {
    const finish = kind === 'extension' ? finishExtensionSignIn : finishUserSignIn
    return signIn(() => authAPI.verifyMfa(challenge, code), finish, kind)
}

function setAuth(token, user) {
    state.token = token
    state.user = user
    state.isAuthenticated = true

    localStorage.setItem('token', token)
    localStorage.setItem('user', JSON.stringify(user))
    if (user.tenant_id) {
        setTenant(user.tenant_id)
        state.currentTenantId = String(user.tenant_id)
    }
}

async function logout() {
    try {
        await authAPI.logout()
    } catch (e) {
        // Ignore errors on logout
    }

    clearAuth()
}

function clearAuth() {
    state.token = null
    state.user = null
    state.isAuthenticated = false
    state.currentTenantId = null
    state.sipCredentials = null

    localStorage.removeItem('token')
    localStorage.removeItem('user')
    forgetTenant()
    forgetLocale()
    localStorage.removeItem('refreshToken')
    localStorage.removeItem('sipCredentials')
    forgetClosedCalls()
}

async function refreshProfile() {
    if (!state.isAuthenticated) return

    try {
        const response = await authAPI.getProfile()
        state.user = response.data
        localStorage.setItem('user', JSON.stringify(response.data))
    } catch (error) {
        if (error.status === 401) {
            clearAuth()
        }
    }
}

async function changePassword(currentPassword, newPassword) {
    state.isLoading = true

    try {
        await authAPI.changePassword(currentPassword, newPassword)
        return { success: true }
    } catch (error) {
        return { success: false, error: error.message }
    } finally {
        state.isLoading = false
    }
}

// Check if user has permission
function hasPermission(permission) {
    if (typeof permissions[permission] === 'function') {
        return permissions[permission]()
    }
    return false
}

// Check role
function hasRole(role) {
    if (Array.isArray(role)) {
        return role.includes(state.user?.role)
    }
    return state.user?.role === role
}

// Tenant Management
async function fetchAvailableTenants() {
    if (!permissions.isSystemAdmin() && !permissions.isTenantAdmin()) return

    try {
        // For system admins, fetch all tenants
        if (permissions.isSystemAdmin()) {
            const response = await systemAPI.listTenants()
            state.tenants = response.data.data || response.data
        }
        // For tenant admins, we might rely on a different endpoint or just the current user's tenant
        // Assuming systemAPI.listTenants handles context or returns appropriate list
        else {
            // If the API supports listing available tenants for the user context
            // state.tenants = [state.user.tenant] // Fallback
        }
    } catch (e) {
        console.error('Failed to fetch tenants', e)
    }
}

// The page to open when this tab changes scope. Moving between tenants keeps
// the same section of the tenant admin (a record page goes back to its list,
// since the record belongs to the old tenant); otherwise that scope's dashboard.
function scopeSwitchPath(fromPath, tenantId) {
    if (tenantId === 'system' || !tenantId) return '/system'
    const m = fromPath.match(/^\/t\/\d+\/admin(\/[a-z-]+)?/)
    return `/t/${tenantId}/admin${m?.[1] || ''}`
}

// Keep state.currentTenantId in step with the page's URL (set by the layout).
// The tenant used last stays remembered for old-style /admin links.
function setCurrentTenant(tenantId) {
    state.currentTenantId = tenantId ? String(tenantId) : null
}

// Export store
export const useAuth = () => ({
    state: readonly(state),
    permissions,
    login,
    adminLogin,
    ssoSignIn,
    verifyMfa,
    logout,
    refreshProfile,
    changePassword,
    hasPermission,
    hasRole,
    clearAuth,
    fetchAvailableTenants,
    scopeSwitchPath,
    setCurrentTenant,
})

export default useAuth
