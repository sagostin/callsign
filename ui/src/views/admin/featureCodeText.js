// What feature codes do, in words: shared by their list and their form.

// Actions of codes that don't run a typed feature.
export const actionTypes = [
  { value: 'voicemail', label: 'Voicemail', icon: 'Voicemail' },
  { value: 'call_forward', label: 'Call Forward', icon: 'ArrowRightLeft' },
  { value: 'dnd', label: 'Do Not Disturb', icon: 'BellOff' },
  { value: 'call_flow_toggle', label: 'Call Flow Toggle', icon: 'Settings' },
  { value: 'caller_id_block', label: 'Hide Caller ID', icon: 'Phone' },
  { value: 'caller_id_show', label: 'Show Another Number', icon: 'Phone' },
  { value: 'call_return', label: 'Call Return', icon: 'PhoneIncoming' },
  { value: 'monitor', label: 'Call Monitoring', icon: 'Mic' },
  { value: 'park', label: 'Valet Park (Auto)', icon: 'ParkingCircle' },
  { value: 'park_slot', label: 'Park to Slot', icon: 'ParkingCircle' },
  { value: 'park_retrieve', label: 'Retrieve from Slot', icon: 'ParkingCircle' },
  { value: 'pickup', label: 'Call Pickup', icon: 'PhoneIncoming' },
  { value: 'intercom', label: 'Intercom', icon: 'Mic' },
  { value: 'page_group', label: 'Page Group', icon: 'Users' },
  { value: 'transfer', label: 'Transfer', icon: 'Phone' },
  { value: 'record', label: 'Recording', icon: 'Mic' },
  { value: 'speed_dial', label: 'Speed Dial', icon: 'Hash' },
  { value: 'queue_login', label: 'Agent Login', icon: 'LogIn' },
  { value: 'queue_logout', label: 'Agent Logout', icon: 'LogOut' },
  { value: 'conference', label: 'Conference', icon: 'Video' },
  { value: 'audio_test', label: 'Audio Test', icon: 'AudioLines' },
  { value: 'webhook', label: 'Webhook', icon: 'Webhook' },
  { value: 'lua', label: 'Lua Script', icon: 'Code' },
  { value: 'custom', label: 'Custom', icon: 'Settings' }
]

export const formatAction = (action) => actionTypes.find((t) => t.value === action)?.label || action

// Whether an option of a feature applies, given the others.
export const paramVisible = (param, params) =>
  !param.show_when || Object.entries(param.show_when).every(([dep, vals]) => vals.includes(params[dep]))
