// The two admin menus. "Go to page" searches the same entries.
//   module: hidden when the tenant doesn't have that module
//   also:   other words people search for, such as a page's old name
//   sub:    drawn indented, under the entry above
//   folds:  the group can be folded away; `open` starts it unfolded
import {
  Activity, AlarmClock, Archive, AudioLines, BarChart3, BookKey, Building, Cable, ClipboardList, Clock, Container, Download,
  FileCode, GalleryVerticalEnd, Gauge, GitMerge, Globe, Hash, IdCard, Layers, LayoutDashboard, ListOrdered, MapPin,
  Megaphone, Menu, MessageCircle, MessageSquare, MonitorSmartphone, Network, Phone, PhoneCall, PhoneForwarded,
  PhoneIncoming, PlayCircle, PlugZap, Printer, Search, Server, Settings, Shield, ShieldBan, SlidersHorizontal, Smartphone, Split,
  Terminal, Users, Video, Voicemail, Volume2, Zap,
} from 'lucide-vue-next'

export const TENANT_MENU = [
  { title: 'Overview', items: [
    { label: 'Dashboard', to: '/admin', icon: LayoutDashboard },
    { label: 'Operator Panel', to: '/admin/operator-panel', icon: Activity },
    { label: 'Call History', to: '/admin/cdr', icon: PhoneCall, also: 'cdr call records' },
    { label: 'Reports', to: '/admin/reports', icon: BarChart3 },
  ] },
  { title: 'Extensions', folds: true, open: true, items: [
    { label: 'Extensions', to: '/admin/extensions', icon: Phone, also: 'users phones' },
    { label: 'Extension Profiles', to: '/admin/extension-profiles', icon: Users },
    { label: 'Classes of Service', to: '/admin/classes-of-service', icon: IdCard, also: 'permissions' },
    { label: 'Voicemail', to: '/admin/voicemail-manager', icon: Voicemail, module: 'voicemail', also: 'mailboxes' },
    { label: 'Feature Codes', to: '/admin/feature-codes', icon: Hash, also: 'star codes' },
    { label: 'Speed Dials', to: '/admin/speed-dials', icon: Zap },
    { label: 'Paging', to: '/admin/paging', icon: Volume2, also: 'page groups intercom' },
  ] },
  { title: 'Devices', folds: true, items: [
    { label: 'Devices', to: '/admin/devices', icon: MonitorSmartphone, also: 'phones' },
    { label: 'Signed In', to: '/admin/signed-in', icon: PlugZap, also: 'registrations sip online softphones apps sign out' },
    { label: 'Device Profiles', to: '/admin/device-profiles', icon: Layers },
    { label: 'Device Templates', to: '/admin/devices/templates', icon: FileCode },
    { label: 'Provisioning', to: '/admin/provisioning', icon: SlidersHorizontal },
  ] },
  { title: 'Numbers', folds: true, items: [
    { label: 'Numbers', to: '/admin/routing', icon: PhoneIncoming, also: 'dids routing' },
    { label: 'Number Lists', to: '/admin/number-lists', icon: ListOrdered },
    { label: 'Call Block', to: '/admin/call-block', icon: ShieldBan, also: 'blocked numbers' },
  ] },
  { title: 'Inbound Calls', folds: true, items: [
    { label: 'Call Flows', to: '/admin/call-flows', icon: GitMerge, also: 'toggles switches day night' },
    { label: 'Time Conditions', to: '/admin/time-conditions', icon: Clock, also: 'schedules business hours holidays' },
    { label: 'IVR Menus', to: '/admin/ivr', icon: Menu, also: 'auto attendant' },
    { label: 'Ring Groups', to: '/admin/ring-groups', icon: PhoneForwarded },
    { label: 'Queues', to: '/admin/queues', icon: GalleryVerticalEnd, module: 'call_center', also: 'call center agents' },
    { label: 'Wallboard', to: '/admin/queues/wallboard', icon: Gauge, module: 'call_center', sub: true },
    { label: 'Bridges', to: '/admin/bridges', icon: Network },
  ] },
  { title: 'Outbound Calls', folds: true, items: [
    { label: 'Routing Rules', to: '/admin/routing-rules', icon: Split, also: 'routes' },
    { label: 'Account Codes', to: '/admin/account-codes', icon: BookKey },
    { label: 'Own Trunks', to: '/admin/own-trunks', icon: Cable, also: 'carriers gateways' },
    { label: 'Dial Plans', to: '/admin/dial-plans', icon: FileCode },
    { label: 'Dial Plan Viewer', to: '/admin/routing/viewer', icon: Search },
  ] },
  { title: 'Communications', folds: true, items: [
    { label: 'Messaging', to: '/admin/messaging', icon: MessageSquare, module: 'texting', also: 'texts sms' },
    { label: 'Messaging Numbers', to: '/admin/messaging-numbers', icon: Smartphone, module: 'texting', also: 'texts sms' },
    { label: 'Chat', to: '/admin/chat', icon: MessageCircle },
    { label: 'Conferences', to: '/admin/conferences', icon: Video, module: 'conference', also: 'meetings' },
    { label: 'Fax Server', to: '/admin/fax', icon: Printer, module: 'fax' },
    { label: 'Call Broadcast', to: '/admin/call-broadcast', icon: Megaphone, module: 'call_broadcast' },
    { label: 'Scheduled Calls', to: '/admin/wake-up-calls', icon: AlarmClock, also: 'wake-up reminder' },
  ] },
  { title: 'Media & Recordings', folds: true, items: [
    { label: 'Call Recordings', to: '/admin/call-recordings', icon: PlayCircle, module: 'recording' },
    { label: 'Audio', to: '/admin/audio', icon: Volume2, also: 'recordings audio library music on hold moh streams prompts sounds announcements ai greetings' },
  ] },
  { title: 'Settings', folds: true, items: [
    { label: 'Tenant Settings', to: '/admin/settings', icon: Settings },
    { label: 'Locations', to: '/admin/locations', icon: MapPin, also: 'emergency address e911' },
    { label: 'Audit Log', to: '/admin/audit-log', icon: ClipboardList },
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
    { label: 'Audio', to: '/system/audio', icon: Volume2, also: 'sounds recordings music on hold moh prompts phrases media' },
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
