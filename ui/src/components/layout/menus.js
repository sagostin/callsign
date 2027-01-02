// The two admin menus. "Go to page" searches the same entries.
//   module: hidden when the tenant doesn't have that module
//   also:   other words people search for, such as a page's old name
//   sub:    drawn indented, under the entry above
//   area:   what a permission group must open to show it (services/access.js)
//   look:   there is nothing to change on it
//   pages:  other pages that belong to it
//   folds:  the group can be folded away; `open` starts it unfolded
import {
  Activity, AlarmClock, Archive, AudioLines, BarChart3, BookKey, BookUser, Building, Building2, Cable, ClipboardList, Clock, Container, Download,
  FileCode, GalleryVerticalEnd, Gauge, GitMerge, Globe, Hash, IdCard, Languages, Layers, LayoutDashboard, ListOrdered, MapPin,
  Megaphone, Menu, MessageCircle, MessageSquare, MessageSquareText, MonitorSmartphone, Network, Phone, PhoneCall, PhoneForwarded,
  PhoneIncoming, PlayCircle, PlugZap, Printer, Search, Server, Settings, Shield, ShieldBan, ShieldCheck, SlidersHorizontal, Smartphone, Split,
  Tag, Terminal, UserCog, Users, Video, Voicemail, Volume2, Zap, OctagonAlert
} from 'lucide-vue-next'

export const TENANT_MENU = [
  { title: 'Overview', items: [
    { label: 'Dashboard', to: '/admin', area: 'live', look: true, icon: LayoutDashboard },
    { label: 'Operator Panel', to: '/admin/operator-panel', area: 'live', icon: Activity },
    { label: 'Call History', to: '/admin/cdr', area: 'history', look: true, icon: PhoneCall, also: 'cdr call records' },
    { label: 'Call Results', to: '/admin/call-results', area: 'history', icon: Tag, sub: true, also: 'dispositions outcomes tags notes' },
    { label: 'Reports', to: '/admin/reports', area: 'history', look: true, icon: BarChart3 },
  ] },
  { title: 'Extensions', folds: true, open: true, items: [
    { label: 'Extensions', to: '/admin/extensions', area: 'extensions', icon: Phone, also: 'users phones' },
    { label: 'Extension Profiles', to: '/admin/extension-profiles', area: 'extensions', icon: Users },
    { label: 'Classes of Service', to: '/admin/classes-of-service', area: 'extensions', icon: IdCard, also: 'permissions' },
    { label: 'Voicemail', to: '/admin/voicemail-manager', area: 'voicemail', icon: Voicemail, module: 'voicemail', also: 'mailboxes' },
    { label: 'Feature Codes', to: '/admin/feature-codes', area: 'extensions', icon: Hash, also: 'star codes' },
    { label: 'Speed Dials', to: '/admin/speed-dials', area: 'extensions', icon: Zap },
    { label: 'Paging', to: '/admin/paging', area: 'extensions', icon: Volume2, also: 'page groups intercom' },
  ] },
  { title: 'Devices', folds: true, items: [
    { label: 'Devices', to: '/admin/devices', area: 'devices', icon: MonitorSmartphone, also: 'phones' },
    { label: 'Signed In', to: '/admin/signed-in', area: 'devices', icon: PlugZap, also: 'registrations sip online softphones apps sign out' },
    { label: 'Device Profiles', to: '/admin/device-profiles', area: 'devices', icon: Layers },
    { label: 'Device Templates', to: '/admin/devices/templates', area: 'devices', icon: FileCode },
    { label: 'Provisioning', to: '/admin/provisioning', area: 'devices', icon: SlidersHorizontal },
  ] },
  { title: 'Numbers', folds: true, items: [
    { label: 'Numbers', to: '/admin/routing', area: 'numbers', pages: ['/admin/numbers'], icon: PhoneIncoming, also: 'dids routing' },
    { label: 'Number Lists', to: '/admin/number-lists', area: 'outbound', icon: ListOrdered },
    { label: 'Call Block', to: '/admin/call-block', area: 'numbers', icon: ShieldBan, also: 'blocked numbers' },
  ] },
  { title: 'Inbound Calls', folds: true, items: [
    { label: 'Call Flows', to: '/admin/call-flows', area: 'hours', icon: GitMerge, also: 'toggles switches day night' },
    { label: 'Time Conditions', to: '/admin/time-conditions', area: 'hours', icon: Clock, also: 'schedules business hours holidays' },
    { label: 'IVR Menus', to: '/admin/ivr', area: 'inbound', icon: Menu, also: 'auto attendant' },
    { label: 'Ring Groups', to: '/admin/ring-groups', area: 'inbound', icon: PhoneForwarded },
    { label: 'Queues', to: '/admin/queues', area: 'inbound', icon: GalleryVerticalEnd, module: 'call_center', also: 'call center agents' },
    { label: 'Wallboard', to: '/admin/queues/wallboard', area: ['live', 'inbound'], icon: Gauge, module: 'call_center', sub: true },
    { label: 'Skills', to: '/admin/queues/skills', area: 'inbound', icon: Languages, module: 'call_center', sub: true, also: 'skill based routing language agents' },
    { label: 'Bridges', to: '/admin/bridges', area: 'inbound', icon: Network },
  ] },
  { title: 'Outbound Calls', folds: true, items: [
    { label: 'Routing Rules', to: '/admin/routing-rules', area: 'outbound', icon: Split, also: 'routes' },
    { label: 'Call Limits', to: '/admin/call-limits', area: 'outbound', icon: OctagonAlert, also: 'toll fraud international countries' },
    { label: 'Account Codes', to: '/admin/account-codes', area: 'outbound', icon: BookKey },
    { label: 'Own Trunks', to: '/admin/own-trunks', area: 'outbound', icon: Cable, also: 'carriers gateways' },
    { label: 'Dial Plans', to: '/admin/dial-plans', area: 'outbound', icon: FileCode },
    { label: 'Dial Plan Viewer', to: '/admin/routing/viewer', area: 'outbound', look: true, icon: Search },
  ] },
  { title: 'Communications', folds: true, items: [
    { label: 'Messaging', to: '/admin/messaging', area: 'messages', icon: MessageSquare, module: 'texting', also: 'texts sms' },
    { label: 'Messaging Numbers', to: '/admin/messaging-numbers', area: 'messages', icon: Smartphone, module: 'texting', also: 'texts sms' },
    { label: 'Ready-made Replies', to: '/admin/text-replies', area: 'messages', icon: MessageSquareText, module: 'texting', also: 'texts sms templates canned snippets' },
    { label: 'Contacts', to: '/admin/contacts', area: 'messages', icon: BookUser, also: 'phonebook address book directory customers' },
    { label: 'Chat', to: '/admin/chat', area: 'messages', icon: MessageCircle },
    { label: 'Conferences', to: '/admin/conferences', area: 'conferences', icon: Video, module: 'conference', also: 'meetings' },
    { label: 'Fax Server', to: '/admin/fax', area: 'fax', icon: Printer, module: 'fax' },
    { label: 'Call Broadcast', to: '/admin/call-broadcast', area: 'broadcasts', icon: Megaphone, module: 'call_broadcast' },
    { label: 'Scheduled Calls', to: '/admin/wake-up-calls', area: 'broadcasts', icon: AlarmClock, also: 'wake-up reminder' },
  ] },
  { title: 'Media & Recordings', folds: true, items: [
    { label: 'Call Recordings', to: '/admin/call-recordings', area: 'recordings', icon: PlayCircle, module: 'recording' },
    { label: 'Audio', to: '/admin/audio', area: 'audio', icon: Volume2, also: 'recordings phrases audio library music on hold moh streams prompts sounds announcements ai greetings' },
  ] },
  { title: 'Settings', folds: true, items: [
    { label: 'Tenant Settings', to: '/admin/settings', area: 'settings', icon: Settings },
    { label: 'Sites', to: '/admin/sites', area: 'settings', icon: Building2, also: 'offices branches' },
    { label: 'Locations', to: '/admin/locations', area: 'settings', icon: MapPin, also: 'emergency address e911' },
    { label: 'Admin Users', to: '/admin/users', area: 'full', icon: UserCog, also: 'admins accounts access logins' },
    { label: 'Permission Groups', to: '/admin/permission-groups', area: 'full', icon: ShieldCheck, also: 'roles access rights' },
    { label: 'Audit Log', to: '/admin/audit-log', area: 'full', look: true, icon: ClipboardList },
  ] },
]

export const SYSTEM_MENU = [
  { title: 'Overview', items: [
    { label: 'Dashboard', to: '/system', icon: LayoutDashboard },
    { label: 'System Logs', to: '/system/logs', icon: Terminal },
  ] },
  { title: 'Tenants', items: [
    { label: 'Tenants', to: '/system/tenants', icon: Building },
    { label: 'Tenant Profiles', to: '/system/profiles', icon: Layers },
    { label: 'Numbers', to: '/system/numbers', icon: PhoneIncoming, also: 'dids phone numbers' },
  ] },
  { title: 'Media', items: [
    { label: 'Audio', to: '/system/audio', icon: Volume2, also: 'sounds recordings phrases music on hold moh prompts media' },
  ] },
  { title: 'Devices', items: [
    { label: 'Device Templates', to: '/system/provisioning-templates', icon: FileCode },
    { label: 'Firmware Updates', to: '/system/firmware', icon: Download },
  ] },
  { title: 'Infrastructure', items: [
    { label: 'Servers', to: '/system/infrastructure', icon: Server },
    { label: 'SIP Profiles', to: '/system/sip-profiles', icon: Network },
    { label: 'Access Control', to: '/system/acls', icon: Shield },
    { label: 'Trunks', to: '/system/trunks', icon: Cable, also: 'carriers gateways' },
    { label: 'System Routing', to: '/system/routing', icon: GitMerge },
    { label: 'Call Limits', to: '/system/call-limits', icon: OctagonAlert, also: 'toll fraud' },
    { label: 'Block List', to: '/system/call-blocks', icon: ShieldBan },
    { label: 'Global Dial Plans', to: '/system/global-dial-plans', icon: Globe },
    { label: 'Messaging', to: '/system/messaging', icon: MessageSquare },
    { label: 'AI Providers', to: '/system/ai', icon: AudioLines },
    { label: 'Config Inspector', to: '/system/config-inspector', icon: Container },
  ] },
  { title: 'System', items: [
    { label: 'Audit Log', to: '/system/audit-log', icon: ClipboardList },
    { label: 'Global Settings', to: '/system/settings', icon: Settings },
    { label: 'Security', to: '/system/security', icon: Shield },
    { label: 'Backups', to: '/system/backups', icon: Archive },
  ] },
]
