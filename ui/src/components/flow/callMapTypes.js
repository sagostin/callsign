// What each kind of step in the call map (GET /call-map) looks like and
// where it is edited. Icons match the IVR editor's (ivrNodes.js).
import {
  PhoneIncoming, Split, User, PhoneCall, Users, Layers, Clock, ToggleLeft, Video, Voicemail, Printer,
  PhoneForwarded, PhoneOff, Terminal, Megaphone, Hash, Phone, Grid3x3, Volume2, TriangleAlert,
} from 'lucide-vue-next'

export const MAP_TYPES = {
  number: { label: 'Number', icon: PhoneIncoming, tone: 'entry', edit: (id) => `/admin/numbers/${id}` },
  number_group: { label: 'Numbers', icon: PhoneIncoming, tone: 'entry' },
  route: { label: 'Inbound route', icon: Split, tone: 'entry', edit: (id) => `/admin/dial-plans/${id}` },
  time_condition: { label: 'Time condition', icon: Clock, tone: 'logic', edit: (id) => `/admin/time-conditions/${id}` },
  call_flow: { label: 'Call flow', icon: ToggleLeft, tone: 'logic', edit: (id) => `/admin/call-flows/${id}` },
  ivr: { label: 'IVR menu', icon: Layers, tone: 'menu', edit: (id) => `/admin/ivr/menus/${id}` },
  ring_group: { label: 'Ring group', icon: PhoneCall, tone: 'people', edit: (id) => `/admin/ring-groups/${id}` },
  queue: { label: 'Queue', icon: Users, tone: 'people', edit: (id) => `/admin/queues/${id}` },
  extension: { label: 'Extension', icon: User, tone: 'people', edit: (id) => `/admin/extensions/${id}` },
  phone: { label: 'Phone only', icon: Phone, tone: 'people', edit: (id) => `/admin/extensions/${id}` },
  dialed: { label: 'Dial by extension', icon: Grid3x3, tone: 'people' },
  conference: { label: 'Conference', icon: Video, tone: 'people', edit: (id) => `/admin/conferences/${id}` },
  page_group: { label: 'Paging group', icon: Megaphone, tone: 'people', edit: (id) => `/admin/paging/${id}` },
  bridge: { label: 'Bridge', icon: PhoneForwarded, tone: 'people', edit: () => '/admin/bridges' },
  voicemail: { label: 'Voicemail', icon: Voicemail, tone: 'end', edit: () => '/admin/voicemail-manager' },
  fax_box: { label: 'Fax box', icon: Printer, tone: 'end', edit: (id) => `/admin/fax/${id}` },
  external: { label: 'Outside number', icon: PhoneForwarded, tone: 'end' },
  feature_code: { label: 'Feature code', icon: Hash, tone: 'end', edit: (id) => `/admin/feature-codes/${id}` },
  playback: { label: 'Sound', icon: Volume2, tone: 'end' },
  custom: { label: 'Custom action', icon: Terminal, tone: 'end' },
  hangup: { label: 'Hang up', icon: PhoneOff, tone: 'end' },
  missing: { label: 'Doesn’t connect', icon: TriangleAlert, tone: 'bad' },
}

export const mapType = (t) => MAP_TYPES[t] || { label: t, icon: Phone, tone: 'end' }

export const editPath = (n) => (n.ref_id && mapType(n.type).edit ? mapType(n.type).edit(n.ref_id) : '')
