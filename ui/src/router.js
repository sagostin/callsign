import { createRouter, createWebHistory } from 'vue-router'
import Overview from './views/admin/Overview.vue'
import TemplateDetail from './views/admin/TemplateDetail.vue'
import UserVoicemail from './views/user/Voicemail.vue'
import UserContacts from './views/user/Contacts.vue'
import UserHistory from './views/user/History.vue'
import Login from './views/auth/Login.vue'
import AdminLogin from './views/auth/AdminLogin.vue'
import { getTenantId, setTenant, tenantFromPath, isTenantAdminPath, scopedAdminPath } from './services/tenantContext'
import { loadModules } from './services/modules'
import { loadLocale } from './services/locale'
import { insteadOf } from './services/access'

// Old addresses of what is now a tab of the Audio page
const audioTab = (tab, more = {}) => (to) => ({ path: to.path.replace(/\/(audio-library|ai-greetings|music-on-hold)(\/.*)?$/, '/audio'), query: { tab, ...more } })

// An old tenant address of a page that is the provider's: system admins go
// to the System page, others to a page of the tenant's.
const providerPage = (systemPath, tenantPage) => (to) => {
  const role = JSON.parse(localStorage.getItem('user') || 'null')?.role
  return role === 'system_admin' ? systemPath : to.path.replace(/\/admin\/.*$/, `/admin/${tenantPage}`).replace(/\/$/, '')
}

const NotFound = () => import('./views/NotFound.vue')

const routes = [
  // Auth Routes
  { path: '/login', component: Login, name: 'Login' },
  { path: '/admin/login', component: AdminLogin, name: 'AdminLogin' },
  { path: '/forgot-password', component: () => import('./views/auth/ForgotPassword.vue'), name: 'ForgotPassword' },
  { path: '/reset-password', component: () => import('./views/auth/ResetPassword.vue'), name: 'ResetPassword' },
  // Two-step sign-in is required and not set up yet: the only page there is
  { path: '/setup-two-step', component: () => import('./views/auth/SetupTwoStep.vue'), name: 'SetupTwoStep' },

  // User Portal Layout (Root)
  {
    path: '',
    component: () => import('./layouts/UserLayout.vue'),
    children: [
      { path: '', redirect: '/dialer' },
      { path: 'dialer', component: () => import('./views/user/Softphone.vue'), name: 'PortalDialer' },
      { path: 'messages', component: () => import('./views/admin/Messaging.vue'), name: 'PortalMessages' },
      { path: 'voicemail', component: UserVoicemail, name: 'PortalVoicemail' },
      { path: 'conferences', component: () => import('./views/user/UserConferences.vue'), name: 'PortalConferences' },
      { path: 'fax', component: () => import('./views/user/UserFax.vue'), name: 'PortalFax' },
      { path: 'contacts', component: UserContacts, name: 'PortalContacts' },
      { path: 'recordings', component: () => import('./views/user/UserRecordings.vue'), name: 'PortalRecordings' },
      { path: 'greetings', component: () => import('./views/user/UserGreetings.vue'), name: 'PortalGreetings' },
      { path: 'history', component: UserHistory, name: 'PortalHistory' },
      { path: 'settings', component: () => import('./views/user/UserSettings.vue'), name: 'PortalSettings' },
      { path: ':pathMatch(.*)*', component: NotFound, name: 'PortalNotFound' },
    ]
  },

  // Tenant Admin Layout: /t/<tenantId>/admin/...
  // The tenant is part of the URL so a link says which tenant it is for.
  {
    path: '/t/:tenantId(\\d+)/admin',
    component: () => import('./components/layout/LayoutShell.vue'),
    children: [
      { path: '', component: Overview, name: 'Overview' },
      { path: 'account', component: () => import('./views/admin/MyAccount.vue'), name: 'TenantMyAccount' },
      { path: 'extensions', component: () => import('./views/admin/Extensions.vue'), name: 'Extensions' },
      { path: 'contacts', component: () => import('./views/admin/Contacts.vue'), name: 'AdminContacts' },
      { path: 'contacts/import', component: () => import('./views/admin/ContactImport.vue'), name: 'ContactImport' },
      { path: 'contacts/new', component: () => import('./views/admin/ContactForm.vue'), name: 'ContactNew' },
      { path: 'contacts/:id', component: () => import('./views/admin/ContactForm.vue'), name: 'ContactEdit' },
      { path: 'extensions/import', component: () => import('./views/admin/ExtensionImport.vue'), name: 'ExtensionImport' },
      { path: 'extensions/new', component: () => import('./views/admin/ExtensionDetail.vue'), name: 'ExtensionDetailNew' },
      { path: 'extensions/:id', component: () => import('./views/admin/ExtensionDetail.vue'), name: 'ExtensionDetail' },
      { path: 'conferences', component: () => import('./views/admin/Conferences.vue'), name: 'Conferences' },
      { path: 'conferences/new', component: () => import('./views/admin/ConferenceForm.vue'), name: 'ConferenceFormNew' },
      { path: 'conferences/:id', component: () => import('./views/admin/ConferenceForm.vue'), name: 'ConferenceFormEdit' },
      { path: 'conferences/:id/live', component: () => import('./views/admin/ConferenceConsole.vue'), name: 'ConferenceConsole' },

      { path: 'wake-up-calls', component: () => import('./views/admin/WakeUpCalls.vue'), name: 'WakeUpCalls' },
      { path: 'wake-up-calls/new', component: () => import('./views/admin/WakeUpCallForm.vue'), name: 'WakeUpCallFormNew' },
      { path: 'wake-up-calls/:id', component: () => import('./views/admin/WakeUpCallForm.vue'), name: 'WakeUpCallFormEdit' },

      { path: 'ivr', component: () => import('./views/admin/IVR.vue'), name: 'IVR' },
      { path: 'ivr/menus/new', component: () => import('./views/admin/IVRMenuForm.vue'), name: 'IVRMenuFormNew' },
      { path: 'ivr/menus/:id', component: () => import('./views/admin/IVRMenuForm.vue'), name: 'IVRMenuForm' },

      { path: 'call-flows', component: () => import('./views/admin/CallFlows.vue'), name: 'CallFlows' },
      { path: 'call-flows/new', component: () => import('./views/admin/CallFlowForm.vue'), name: 'CallFlowFormNew' },
      { path: 'call-flows/:id', component: () => import('./views/admin/CallFlowForm.vue'), name: 'CallFlowFormEdit' },

      { path: 'chat', component: () => import('./views/admin/Chat.vue'), name: 'Chat' },

      // Its flows are switched on the Call Flows page
      { path: 'toggles', redirect: (to) => ({ path: to.path.replace(/toggles$/, 'call-flows'), query: { view: 'switches' } }) },

      { path: 'call-results', component: () => import('./views/admin/CallResults.vue'), name: 'CallResults' },
      { path: 'cdr', component: () => import('./views/admin/CDR.vue'), name: 'CDR' },

      { path: 'routing', component: () => import('./views/admin/Routing.vue'), name: 'Routing' },
      { path: 'routing/viewer', component: () => import('./views/admin/DialPlanViewer.vue'), name: 'DialPlanViewer' },
      { path: 'routing/debug', redirect: (to) => to.path.replace(/debug$/, 'viewer') }, // its old name
      { path: 'feature-codes', component: () => import('./views/admin/FeatureCodes.vue'), name: 'TenantFeatureCodes' },
      { path: 'feature-codes/new', component: () => import('./views/admin/FeatureCodeForm.vue'), name: 'FeatureCodeNew' },
      { path: 'feature-codes/:id', component: () => import('./views/admin/FeatureCodeForm.vue'), name: 'FeatureCodeEdit' },
      // Legacy routes kept for form access
      { path: 'numbers/new', component: () => import('./views/admin/NumberForm.vue'), name: 'NumberForm' },
      { path: 'numbers/:id', component: () => import('./views/admin/NumberDetail.vue'), name: 'NumberDetail' },

      { path: 'call-limits', component: () => import('./views/admin/CallLimits.vue'), name: 'CallLimits' },
      { path: 'account-codes', component: () => import('./views/admin/AccountCodes.vue'), name: 'AccountCodes' },
      { path: 'own-trunks', component: () => import('./views/admin/OwnTrunks.vue'), name: 'OwnTrunks' },
      { path: 'number-lists', component: () => import('./views/admin/NumberLists.vue'), name: 'NumberLists' },
      { path: 'routing-rules', component: () => import('./views/admin/RoutingRules.vue'), name: 'RoutingRules' },
      { path: 'dial-plans', component: () => import('./views/admin/DialPlans.vue'), name: 'DialPlans' },
      { path: 'dial-plans/new', component: () => import('./views/admin/DialPlanForm.vue'), name: 'DialPlanFormNew' },
      { path: 'dial-plans/:id', component: () => import('./views/admin/DialPlanForm.vue'), name: 'DialPlanFormEdit' },

      { path: 'devices', component: () => import('./views/admin/Devices.vue'), name: 'Devices' },
      { path: 'signed-in', component: () => import('./views/admin/SignedIn.vue'), name: 'SignedIn' },
      { path: 'devices/templates', component: () => import('./views/admin/DeviceTemplates.vue'), name: 'DeviceTemplates' },
      { path: 'devices/templates/:id', component: TemplateDetail, name: 'TemplateDetail' },
      { path: 'devices/:id', component: () => import('./views/admin/DeviceForm.vue'), name: 'DeviceForm' },
      { path: 'device-profiles', component: () => import('./views/admin/DeviceProfiles.vue'), name: 'DeviceProfiles' },
      { path: 'device-profiles/new', component: () => import('./views/admin/DeviceProfileForm.vue'), name: 'DeviceProfileNew' },
      { path: 'device-profiles/:id', component: () => import('./views/admin/DeviceProfileForm.vue'), name: 'DeviceProfileEdit' },
      { path: 'provisioning', component: () => import('./views/admin/TenantProvisioning.vue'), name: 'TenantProvisioning' },
      { path: 'queues', component: () => import('./views/admin/Queues.vue'), name: 'Queues' },
      { path: 'queues/skills', component: () => import('./views/admin/QueueSkills.vue'), name: 'QueueSkills' },
      { path: 'queues/new', component: () => import('./views/admin/QueueForm.vue'), name: 'QueueFormNew' },
      { path: 'queues/:id', component: () => import('./views/admin/QueueForm.vue'), name: 'QueueFormEdit' },

      { path: 'bridges', component: () => import('./views/admin/Bridges.vue'), name: 'Bridges' },

      // The provider's trunks are under System; a tenant has its own ones
      { path: 'trunks/:id?', redirect: providerPage('/system/trunks', 'own-trunks') },
      { path: 'gateways', redirect: providerPage('/system/trunks', 'own-trunks') },

      { path: 'call-block', component: () => import('./views/admin/CallBlock.vue'), name: 'CallBlock' },

      { path: 'call-broadcast', component: () => import('./views/admin/CallBroadcast.vue'), name: 'CallBroadcast' },
      { path: 'call-broadcast/new', component: () => import('./views/admin/CallBroadcastForm.vue'), name: 'CallBroadcastFormNew' },
      { path: 'call-broadcast/:id', component: () => import('./views/admin/CallBroadcastDetail.vue'), name: 'CallBroadcastDetail' },
      { path: 'call-broadcast/:id/edit', component: () => import('./views/admin/CallBroadcastForm.vue'), name: 'CallBroadcastFormEdit' },

      { path: 'speed-dials', component: () => import('./views/admin/SpeedDials.vue'), name: 'SpeedDials' },
      { path: 'speed-dials/new', component: () => import('./views/admin/SpeedDialForm.vue'), name: 'SpeedDialNew' },
      { path: 'speed-dials/:id', component: () => import('./views/admin/SpeedDialForm.vue'), name: 'SpeedDialEdit' },
      { path: 'extension-profiles', component: () => import('./views/admin/ExtensionProfiles.vue'), name: 'ExtensionProfiles' },
      { path: 'extension-profiles/:id', component: () => import('./views/admin/ExtensionProfile.vue'), name: 'ExtensionProfile' },
      { path: 'classes-of-service', component: () => import('./views/admin/ClassesOfService.vue'), name: 'ClassesOfService' },

      { path: 'paging', component: () => import('./views/admin/Paging.vue'), name: 'Paging' },
      { path: 'paging/new', component: () => import('./views/admin/PagingForm.vue'), name: 'PageGroupNew' },
      { path: 'paging/:id', component: () => import('./views/admin/PagingForm.vue'), name: 'PageGroupEdit' },

      { path: 'ring-groups', component: () => import('./views/admin/RingGroups.vue'), name: 'RingGroups' },
      { path: 'ring-groups/new', component: () => import('./views/admin/RingGroupForm.vue'), name: 'RingGroupFormNew' },
      { path: 'ring-groups/:id', component: () => import('./views/admin/RingGroupForm.vue'), name: 'RingGroupFormEdit' },

      { path: 'queues/wallboard', component: () => import('./views/admin/QueueWallboard.vue'), name: 'QueueWallboard' },

      { path: 'operator-panel', component: () => import('./views/admin/OperatorPanel.vue'), name: 'OperatorPanel' },

      { path: 'call-recordings', component: () => import('./views/admin/CallRecordings.vue'), name: 'CallRecordings' },
      { path: 'audio', component: () => import('./views/admin/Audio.vue'), name: 'Audio' },
      { path: 'audio-library', redirect: audioTab('recordings') },
      { path: 'audio-library/new', redirect: audioTab('recordings', { add: 1 }) },
      { path: 'ai-greetings', redirect: audioTab('recordings') },
      { path: 'music-on-hold/:rest(.*)*', redirect: audioTab('music') },

      { path: 'fax', component: () => import('./views/admin/FaxServer.vue'), name: 'FaxServer' },
      { path: 'fax/new', component: () => import('./views/admin/FaxBoxForm.vue'), name: 'FaxBoxFormNew' },
      { path: 'fax/:id', component: () => import('./views/admin/FaxBoxForm.vue'), name: 'FaxBoxFormEdit' },

      { path: 'voicemail-manager', component: () => import('./views/admin/VoicemailBoxes.vue'), name: 'VoicemailBoxes' },
      // Boxes are created and edited in the list's dialog.
      { path: 'voicemail-manager/:rest(.*)', redirect: (to) => to.path.replace(/\/voicemail-manager\/.*$/, '/voicemail-manager') },

      { path: 'messaging', component: () => import('./views/admin/Messaging.vue'), name: 'Messaging' },
      { path: 'messaging-numbers', component: () => import('./views/admin/MessagingNumbers.vue'), name: 'MessagingNumbers' },
      { path: 'text-replies', component: () => import('./views/admin/TextReplies.vue'), name: 'TextReplies' },
      { path: 'sites', component: () => import('./views/admin/Sites.vue'), name: 'Sites' },
      { path: 'sites/new', component: () => import('./views/admin/SiteForm.vue'), name: 'SiteNew' },
      { path: 'sites/:id', component: () => import('./views/admin/SiteForm.vue'), name: 'SiteEdit' },
      { path: 'locations', component: () => import('./views/admin/LocationManager.vue'), name: 'LocationManager' },
      { path: 'reports', component: () => import('./views/admin/Reports.vue'), name: 'Reports' },
      { path: 'audit-log', component: () => import('./views/admin/AuditLog.vue'), name: 'AuditLog' },
      { path: 'users', component: () => import('./views/admin/Users.vue'), name: 'AdminUsers' },
      { path: 'users/new', component: () => import('./views/admin/UserForm.vue'), name: 'AdminUserNew' },
      { path: 'users/:id', component: () => import('./views/admin/UserForm.vue'), name: 'AdminUserEdit' },
      { path: 'permission-groups', component: () => import('./views/admin/PermissionGroups.vue'), name: 'PermissionGroups' },
      { path: 'permission-groups/new', component: () => import('./views/admin/PermissionGroupForm.vue'), name: 'PermissionGroupNew' },
      { path: 'permission-groups/:id', component: () => import('./views/admin/PermissionGroupForm.vue'), name: 'PermissionGroupEdit' },
      { path: 'settings', component: () => import('./views/admin/TenantSettings.vue'), name: 'TenantSettings' },
      { path: 'sip-profiles', redirect: providerPage('/system/sip-profiles', '') },

      { path: 'time-conditions', component: () => import('./views/admin/TimeConditions.vue'), name: 'TimeConditions' },
      { path: 'time-conditions/new', component: () => import('./views/admin/TimeConditionForm.vue'), name: 'TimeConditionFormNew' },
      { path: 'time-conditions/:id', component: () => import('./views/admin/TimeConditionForm.vue'), name: 'TimeConditionFormEdit' },

      // The same records as time conditions
      { path: 'schedules', redirect: '/admin/time-conditions' },
      { path: 'schedules/new', redirect: '/admin/time-conditions/new' },
      { path: 'schedules/:id', redirect: to => `/admin/time-conditions/${to.params.id}` },
      { path: ':pathMatch(.*)*', component: NotFound, name: 'TenantNotFound' },
    ]
  },

  // Old-style /admin/... links (bookmarks, typed URLs, links from elsewhere) go to
  // the same page for the tenant this browser used last.
  {
    path: '/admin/:rest(.*)*',
    redirect: (to) => {
      const id = getTenantId()
      return id ? scopedAdminPath(to.fullPath, id) : '/system'
    },
  },

  // System Admin Layout (Prefix /system)
  {
    path: '/system',
    component: () => import('./components/layout/LayoutShell.vue'),
    children: [
      { path: '', component: () => import('./views/system/Admin.vue'), name: 'SystemDashboard' },
      { path: 'account', component: () => import('./views/admin/MyAccount.vue'), name: 'SystemMyAccount' },
      { path: 'tenants', component: () => import('./views/system/Tenants.vue'), name: 'Tenants' },
      { path: 'tenants/new', component: () => import('./views/system/TenantSetupWizard.vue'), name: 'TenantSetupWizard' },
      { path: 'tenants/import', component: () => import('./views/system/TenantImport.vue'), name: 'TenantImport' },
      { path: 'tenants/:id', component: () => import('./views/system/TenantForm.vue'), name: 'TenantFormEdit' },

      { path: 'profiles', component: () => import('./views/system/TenantProfiles.vue'), name: 'TenantProfiles' },

      { path: 'provisioning-templates', component: () => import('./views/system/ProvisioningTemplates.vue'), name: 'ProvisioningTemplates' },
      { path: 'firmware', component: () => import('./views/system/FirmwareUpdates.vue'), name: 'FirmwareUpdates' },
      { path: 'audio', component: () => import('./views/admin/Audio.vue'), props: { system: true }, name: 'SystemAudio' },
      { path: 'sounds', redirect: '/system/audio?tab=prompts' },
      { path: 'media', redirect: '/system/audio' },
      { path: 'moh', redirect: '/system/audio?tab=music' },
      { path: 'phrases', redirect: '/system/audio?tab=prompts' },

      { path: 'infrastructure', component: () => import('./views/system/Infrastructure.vue'), name: 'Infrastructure' },
      { path: 'numbers', component: () => import('./views/system/SystemNumbers.vue'), name: 'SystemNumbers' },
      { path: 'numbers/new', component: () => import('./views/system/SystemNumberForm.vue'), name: 'SystemNumberNew' },
      { path: 'numbers/:id', component: () => import('./views/system/SystemNumberForm.vue'), name: 'SystemNumberEdit' },
      { path: 'trunks', component: () => import('./views/system/SystemGateways.vue'), name: 'SystemTrunks' },
      { path: 'trunks/new', component: () => import('./views/system/TrunkForm.vue'), name: 'SystemTrunkNew' },
      { path: 'trunks/:id', component: () => import('./views/system/TrunkForm.vue'), name: 'SystemTrunkEdit' },
      { path: 'gateways', redirect: '/system/trunks' }, // legacy redirect
      { path: 'sip-profiles', component: () => import('./views/system/SipProfiles.vue'), name: 'SipProfiles' },
      { path: 'sip-profiles/:id', component: () => import('./views/system/SipProfileForm.vue'), name: 'SipProfileEdit' },
      { path: 'acls', component: () => import('./views/system/ACLProfiles.vue'), name: 'ACLProfiles' },
      { path: 'routing', component: () => import('./views/system/SystemRoutes.vue'), name: 'SystemRoutes' },
      { path: 'call-limits', component: () => import('./views/admin/CallLimits.vue'), name: 'SystemCallLimits', props: { provider: true } },
      { path: 'call-blocks', component: () => import('./views/admin/CallBlock.vue'), name: 'SystemCallBlocks', props: { provider: true } },
      { path: 'global-dial-plans', component: () => import('./views/admin/GlobalDialPlans.vue'), name: 'GlobalDialPlans' },
      { path: 'dial-plans', redirect: '/system/routing' }, // legacy redirect
      // Temporarily disabled phrases routes
      { path: 'logs', component: () => import('./views/system/SystemLogs.vue'), name: 'SystemLogs' },
      { path: 'messaging', component: () => import('./views/system/MessagingProviders.vue'), name: 'MessagingProviders' },
      { path: 'ai', component: () => import('./views/system/AIProviders.vue'), name: 'AIProviders' },
      { path: 'speech', redirect: '/system/ai' },
      { path: 'audit-log', component: () => import('./views/admin/AuditLog.vue'), name: 'SystemAuditLog' },
      { path: 'settings', component: () => import('./views/system/SystemSettings.vue'), name: 'SystemSettings' },
      { path: 'settings/countries/new', component: () => import('./views/system/CountryForm.vue'), name: 'CountryNew' },
      { path: 'settings/countries/:code', component: () => import('./views/system/CountryForm.vue'), name: 'CountryEdit' },
      { path: 'security', component: () => import('./views/system/SystemSecurity.vue'), name: 'SystemSecurity' },
      { path: 'backups', component: () => import('./views/system/Backups.vue'), name: 'SystemBackups' },
      { path: 'config-inspector', component: () => import('./views/system/ConfigInspector.vue'), name: 'ConfigInspector' },
      { path: ':pathMatch(.*)*', component: NotFound, name: 'SystemNotFound' },
    ]
  }
]

const router = createRouter({
  history: createWebHistory(),
  routes,
})

// Views link and navigate to "/admin/..." paths (some 130 places). Scope those
// to the tenant of the page they are on, so links render with the right href
// (copy link, open in new tab) and navigation stays inside the same tenant.
function scopeLocation(to) {
  const id = tenantFromPath(router.currentRoute.value.path) || getTenantId()
  if (!id) return to
  if (typeof to === 'string') return scopedAdminPath(to, id)
  if (to && typeof to === 'object' && typeof to.path === 'string') {
    return { ...to, path: scopedAdminPath(to.path, id) }
  }
  return to
}
for (const method of ['resolve', 'push', 'replace']) {
  const original = router[method].bind(router)
  router[method] = (to, ...rest) => original(scopeLocation(to), ...rest)
}

// Auth guard - check authentication for protected routes
// Pages read the tenant's capability modules (e.g. whether voicemail is on)
// while they set up, for defaults and pickers, so load them before a tenant
// page opens. It's cached per tenant; a failure leaves every module on.
router.beforeResolve(async (to) => {
  if (!localStorage.getItem('token') || to.path === '/system' || to.path.startsWith('/system/')) return
  if (['Login', 'AdminLogin', 'ForgotPassword', 'ResetPassword'].includes(to.name)) return
  if (!getTenantId()) return
  await loadModules()
})

// A tenant admin's own dashboard. Named by tenant: "/admin" goes by the tenant
// this browser used last, and with none remembered it leads back to /system.
const tenantAdminHome = (user) => user.tenant_id ? `/t/${user.tenant_id}/admin` : '/dialer'

router.beforeEach((to, from, next) => {
  const token = localStorage.getItem('token')
  const userStr = localStorage.getItem('user')
  const user = userStr ? JSON.parse(userStr) : null

  // Open to anyone, signed in or not: the link in a reset email
  if (['ForgotPassword', 'ResetPassword'].includes(to.name)) return next()

  // Public routes that don't need auth
  const publicRoutes = ['Login', 'AdminLogin']
  if (publicRoutes.includes(to.name)) {
    // If already logged in, redirect based on role
    if (token && user) {
      if (user.two_step_setup_required) {
        return next('/setup-two-step')
      }
      if (user.role === 'system_admin') {
        return next('/system')
      }
      if (user.role === 'tenant_admin') {
        return next(tenantAdminHome(user))
      }
      return next('/dialer')
    }
    return next()
  }

  // Check if authenticated
  if (!token) {
    // Redirect to appropriate login
    if (to.path.startsWith('/system') || isTenantAdminPath(to.path)) {
      return next('/admin/login')
    }
    return next('/login')
  }

  // A sign-in that can only set up two-step sign-in stays on that page;
  // once it's set up (or no longer required) the page is left behind.
  if (user?.two_step_setup_required) {
    if (to.name !== 'SetupTwoStep') return next('/setup-two-step')
    return next()
  }
  if (to.name === 'SetupTwoStep') {
    return next(user?.role === 'system_admin' ? '/system' : user?.role === 'tenant_admin' ? tenantAdminHome(user) : '/dialer')
  }

  // System admin restrictions
  if (user?.role === 'system_admin') {
    // Block system admin from user portal routes
    const userPortalRoutes = ['', '/', '/dialer', '/messages', '/voicemail', '/conferences', '/fax', '/contacts', '/recordings', '/history', '/settings']
    if (userPortalRoutes.includes(to.path) || to.path.match(/^\/(?!admin|system|t\/)/)) {
      return next('/system')
    }
  }

  // A tenant admin only manages their own tenant: keep the page, fix the tenant
  if (user?.role === 'tenant_admin' && to.params.tenantId && user.tenant_id &&
      String(to.params.tenantId) !== String(user.tenant_id)) {
    return next(to.fullPath.replace(/^\/t\/\d+/, `/t/${user.tenant_id}`))
  }

  // Check role permissions for admin/system routes
  if (to.path.startsWith('/system') && user?.role !== 'system_admin') {
    return next(user?.role === 'tenant_admin' ? tenantAdminHome(user) : '/dialer')
  }

  if (isTenantAdminPath(to.path) && !['system_admin', 'tenant_admin'].includes(user?.role)) {
    return next('/dialer')
  }

  // Pages outside an admin's permission group: the first one they have
  if (isTenantAdminPath(to.path)) {
    const other = insteadOf(to.path, user)
    if (other) return next(scopedAdminPath(other, to.params.tenantId))
  }

  next()
})

// Remember the tenant of the page just opened, so an old-style /admin link and a
// new tab without a tenant in its URL land on the tenant used last.
router.afterEach((to) => {
  if (localStorage.getItem('token') && !to.name?.toString().endsWith('Login')) loadLocale()
  if (to.params.tenantId) setTenant(to.params.tenantId)
})

export default router

