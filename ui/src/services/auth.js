import { reactive, readonly } from 'vue'
import { authAPI, systemAPI } from './api'
import { getTenantId, setTenant, forgetTenant } from './tenantContext'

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
async function login(username, password) {
    state.isLoading = true
    state.error = null

    try {
        const domain = window.location.hostname
        const response = await authAPI.extensionLogin(username, password, domain)
        const { token, extension, sip_user, sip_password, sip_domain } = response.data

        // Store as a user-like object for compatibility
        const user = {
            id: extension.id,
            uuid: extension.uuid,
            username: extension.extension,
            extension: extension.extension,
            tenant_id: extension.tenant_id,
            role: 'user',
            caller_id: extension.caller_id,
        }

        setAuth(token, user)

        // Store SIP credentials for WebRTC
        const sipCreds = { sip_user, sip_password, sip_domain }
        state.sipCredentials = sipCreds
        localStorage.setItem('sipCredentials', JSON.stringify(sipCreds))

        return { success: true, user }
    } catch (error) {
        state.error = error.message || 'Login failed'
        return { success: false, error: state.error }
    } finally {
        state.isLoading = false
    }
}

async function adminLogin(username, password) {
    state.isLoading = true
    state.error = null

    try {
        const domain = window.location.hostname
        const response = await authAPI.adminLogin(username, password, domain)
        const { token, user } = response.data

        setAuth(token, user)
        return { success: true, user }
    } catch (error) {
        state.error = error.message || 'Login failed'
        return { success: false, error: state.error }
    } finally {
        state.isLoading = false
    }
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
    localStorage.removeItem('refreshToken')
    localStorage.removeItem('sipCredentials')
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
