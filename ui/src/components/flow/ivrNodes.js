// The IVR flow node catalog: what each node is, the settings it starts
// with, its output ports, and checks the editor runs before saving.
//
// It mirrors api/models/ivr_flow.go (node types and ports) and the ESL IVR
// engine (api/services/esl/modules/ivr), which is what actually runs the
// flow on a call. Only nodes the engine executes are offered.

import {
  Keyboard, Mic, Volume2, MessageSquare, Globe, Database, Users, PhoneCall,
  PhoneForwarded, Voicemail, PhoneOff, User, GitBranch, Variable, Layers, Hash,
  Clock, CornerDownRight, Play, Send,
} from 'lucide-vue-next'

// Option ports are "opt_<digits>" (models.IVROptionPortPrefix).
export const OPTION_PORT = 'opt_'

export const NODE_TYPES = {
  ivr_start: { label: 'Start', icon: Play, color: 'slate', group: null },

  gather: {
    label: 'Menu', icon: Keyboard, color: 'purple', group: 'input',
    help: 'Plays a prompt and reads keys. Each key can go straight to a destination or out of its own port.',
    defaults: () => ({
      promptType: 'tts', audioFile: '', ttsText: 'Please make your selection.', ttsVoice: 'kal',
      retryAudioFile: '', options: [],
      minDigits: 1, maxDigits: 1, timeout: 5, interDigitTimeout: 2000, terminator: '#', validPattern: '',
      maxRetries: 3, maxTimeouts: 3, invalidSound: '', timeoutSound: '', loopPrompt: true, directDial: false,
    }),
  },
  speech: {
    label: 'Speech Input', icon: Mic, color: 'purple', group: null, // needs an ASR module; kept for saved flows
    help: 'Listens for speech. Needs a speech recognition module in FreeSWITCH (e.g. mod_unimrcp).',
    defaults: () => ({ promptType: 'tts', audioFile: '', ttsText: '', language: 'en-US', hints: '', timeout: 10, variable: 'speech_text' }),
  },

  play_audio: {
    label: 'Play Sound', icon: Volume2, color: 'pink', group: 'audio',
    help: 'Plays a recording, a sound or a tone, then continues.',
    defaults: () => ({ audioFile: '', loop: false }),
  },
  play_tts: {
    label: 'Speak Text', icon: MessageSquare, color: 'pink', group: 'audio',
    help: 'Speaks text with the local Flite voice. ${variables} are filled in.',
    defaults: () => ({ text: '', engine: 'flite', voice: 'kal' }),
  },
  say_digits: {
    label: 'Say Value', icon: Hash, color: 'pink', group: 'audio',
    help: 'Reads a value aloud: digit by digit, as a number, or as money.',
    defaults: () => ({ value: '${caller_input}', format: 'digits' }),
  },

  time_condition: {
    label: 'Time Condition', icon: Clock, color: 'amber', group: 'logic',
    help: 'Branches on one of your time conditions: open, closed or holiday.',
    defaults: () => ({ timeConditionId: '' }),
  },
  condition: {
    label: 'Condition', icon: GitBranch, color: 'amber', group: 'logic',
    help: 'Compares a variable with a value.',
    defaults: () => ({ variable: 'caller_input', operator: '==', value: '' }),
  },
  set_variable: {
    label: 'Set Variable', icon: Variable, color: 'slate', group: 'logic',
    help: 'Stores a value for later nodes.',
    defaults: () => ({ name: '', value: '' }),
  },
  web_request: {
    label: 'Web Request', icon: Globe, color: 'blue', group: 'logic',
    help: 'Calls an HTTP API. Private and local addresses are blocked.',
    defaults: () => ({ method: 'GET', url: '', headers: '', body: '', timeout: 5, responseVar: 'api_response', jsonPath: '', extractedVar: '' }),
  },
  send_sms: {
    label: 'Send SMS', icon: Send, color: 'teal', group: 'logic',
    help: "Texts the caller (or anyone) from one of this tenant's SMS numbers.",
    defaults: () => ({ from: '', to: '${caller_id}', body: '' }),
  },
  database: {
    label: 'REST Lookup', icon: Database, color: 'indigo', group: null, // superseded by web_request
    help: 'Fetches a URL and stores the body. Use Web Request for new flows.',
    defaults: () => ({ connection: 'rest', query: '', resultVar: 'db_result' }),
  },

  transfer: {
    label: 'Go To…', icon: CornerDownRight, color: 'green', group: 'dest',
    help: 'Sends the call to any destination: extension, ring group, queue, time condition, call flow, conference…',
    defaults: () => ({ destType: '', destTarget: '' }),
  },
  extension: { label: 'Extension', icon: User, color: 'green', group: 'dest', destType: 'extension', key: 'extension', defaults: () => ({ extension: '' }) },
  ring_group: { label: 'Ring Group', icon: PhoneCall, color: 'cyan', group: 'dest', destType: 'ring_group', key: 'groupId', defaults: () => ({ groupId: '' }) },
  queue: { label: 'Queue', icon: Users, color: 'cyan', group: 'dest', destType: 'queue', key: 'queueId', module: 'call_center', defaults: () => ({ queueId: '' }) },
  ivr_menu: { label: 'IVR Menu', icon: Layers, color: 'blue', group: 'dest', destType: 'ivr', key: 'menuId', defaults: () => ({ menuId: '' }) },
  voicemail: { label: 'Voicemail', icon: Voicemail, color: 'slate', group: 'dest', destType: 'voicemail', key: 'mailboxId', module: 'voicemail', defaults: () => ({ mailboxId: '' }) },
  external: { label: 'Outside Number', icon: PhoneForwarded, color: 'orange', group: 'dest', destType: 'external', key: 'number', defaults: () => ({ number: '' }) },
  hangup: { label: 'Hang Up', icon: PhoneOff, color: 'red', group: 'dest', defaults: () => ({}) },
}

export const PALETTE_GROUPS = [
  { id: 'input', label: 'Menu' },
  { id: 'audio', label: 'Audio' },
  { id: 'logic', label: 'Logic' },
  { id: 'dest', label: 'Send the call to' },
]

const FIXED_OUTPUTS = {
  ivr_start: [['next', 'Next']],
  gather: [['match', 'Other key', 'green'], ['timeout', 'No input', 'amber'], ['invalid', 'Invalid', 'red']],
  speech: [['recognized', 'Recognized', 'green'], ['timeout', 'Timeout', 'amber'], ['error', 'Error', 'red']],
  play_audio: [['next', 'Next']],
  play_tts: [['next', 'Next']],
  say_digits: [['next', 'Next']],
  web_request: [['success', 'Success', 'green'], ['error', 'Error', 'red']],
  send_sms: [['sent', 'Sent', 'green'], ['error', 'Error', 'red']],
  database: [['success', 'Found', 'green'], ['empty', 'Empty', 'amber'], ['error', 'Error', 'red']],
  condition: [['true', 'True', 'green'], ['false', 'False', 'red']],
  set_variable: [['next', 'Next']],
  time_condition: [['match', 'Open', 'green'], ['nomatch', 'Closed', 'red'], ['holiday', 'Holiday', 'amber']],
}

// A node's output ports: [{ id, label, color }]. A menu adds one per key
// that has no destination of its own.
export function nodeOutputs(node) {
  const fixed = (FIXED_OUTPUTS[node.type] || []).map(([id, label, color]) => ({ id, label, color: color ? `out-${color}` : '' }))
  if (node.type !== 'gather') return fixed
  const keys = (node.config?.options || [])
    .filter((o) => o.digits && !o.destType)
    .map((o) => ({ id: OPTION_PORT + o.digits, label: o.label ? `${o.digits} · ${o.label}` : `Key ${o.digits}`, color: 'out-key' }))
  return [...keys, ...fixed]
}

export function newNodeConfig(type) {
  return NODE_TYPES[type]?.defaults ? NODE_TYPES[type].defaults() : {}
}

// Ports older versions of the editor drew that the engine never returned.
const LEGACY_PORTS = {
  speech: { match: 'recognized', nomatch: 'timeout' },
  send_sms: { failed: 'error' },
  database: { noresults: 'empty' },
  web_request: { timeout: 'error' },
}

// normalizeFlow fixes a loaded flow for the current editor: fills in
// missing settings, renames old ports, and drops connections to ports or
// nodes that don't exist (or a second connection from one port). It
// returns how many connections were dropped.
export function normalizeFlow(flow) {
  const nodes = Array.isArray(flow?.nodes) ? flow.nodes : []
  for (const n of nodes) {
    n.config = { ...newNodeConfig(n.type), ...(n.config || {}) }
    if (n.type === 'gather' && !Array.isArray(n.config.options)) n.config.options = []
    if (n.type === 'database' && n.config.result_variable && !n.config.resultVar) n.config.resultVar = n.config.result_variable
  }
  const byId = Object.fromEntries(nodes.map((n) => [n.id, n]))
  const seen = new Set()
  let dropped = 0
  const connections = []
  for (const c of Array.isArray(flow?.connections) ? flow.connections : []) {
    const src = byId[c.sourceId]
    if (!src || !byId[c.targetId] || c.sourceId === c.targetId) { dropped++; continue }
    const renamed = LEGACY_PORTS[src.type]?.[c.sourceOutput]
    const output = renamed || c.sourceOutput
    const ports = nodeOutputs(src).map((p) => p.id)
    const key = `${c.sourceId}:${output}`
    if (!ports.includes(output) || seen.has(key)) { dropped++; continue }
    seen.add(key)
    connections.push({ ...c, sourceOutput: output, label: portLabel(src, output) })
  }
  return { flow: { nodes, connections }, dropped }
}

export function portLabel(node, portId) {
  return nodeOutputs(node).find((p) => p.id === portId)?.label || portId
}

const VAR_NAME = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/
const VAR_REF = /^\$\{[A-Za-z_][A-Za-z0-9_]{0,63}\}$/
const KEYS = /^[0-9*#]{1,20}$/

// Problems the server would reject, in words, so the editor can point at
// the node before saving. findOption(type, target) checks destinations.
export function nodeProblems(node, { findOption, findType } = {}) {
  const c = node.config || {}
  const out = []
  const dest = (type, target, what) => {
    if (!type) return out.push(`${what}: choose where to send the call`)
    const t = findType?.(type)
    if (!t) return
    if (t.target === 'none') return
    if (!target && target !== 0) return out.push(`${what}: choose a ${t.label.toLowerCase()}`)
    if (type === 'extension' && VAR_REF.test(String(target))) return
    if ((t.target === 'entity' || t.target === 'mailbox') && findOption && !findOption(type, target)) {
      out.push(`${what}: ${t.label} ${target} doesn't exist`)
    }
    if (t.target === 'number' && !/^\+?[0-9*#]+$/.test(String(target))) out.push(`${what}: not a phone number`)
  }
  switch (node.type) {
    case 'gather': {
      if (c.promptType === 'audio' && !c.audioFile) out.push('choose a prompt (or switch to spoken text)')
      if (c.promptType !== 'audio' && !String(c.ttsText || '').trim()) out.push('enter the prompt text')
      const max = Number(c.maxDigits) || 1
      if ((Number(c.minDigits) || 1) > max) out.push('maximum digits is less than minimum digits')
      const seen = new Set()
      for (const o of c.options || []) {
        if (!KEYS.test(o.digits || '')) { out.push(`key "${o.digits || ''}": use 0-9, * or #`); continue }
        if (o.digits.length > max) out.push(`key ${o.digits} is longer than maximum digits (${max})`)
        if (seen.has(o.digits)) out.push(`key ${o.digits} is used twice`)
        seen.add(o.digits)
        if (o.destType) dest(o.destType, o.destTarget, `key ${o.digits}`)
      }
      if (c.validPattern) { try { new RegExp(c.validPattern) } catch { out.push('valid pattern is not a regular expression') } }
      break
    }
    case 'play_audio': if (!c.audioFile) out.push('choose a sound'); break
    case 'play_tts': if (!String(c.text || '').trim()) out.push('enter the text to speak'); break
    case 'say_digits': if (!String(c.value || '').trim()) out.push('enter a value'); break
    case 'web_request':
      if (!/^https?:\/\//i.test(String(c.url || '').trim())) out.push('enter an http(s) URL')
      if (String(c.headers || '').trim()) { try { const h = JSON.parse(c.headers); if (typeof h !== 'object' || Array.isArray(h)) throw 0 } catch { out.push('headers must be a JSON object') } }
      break
    case 'database': if (c.connection !== 'rest') out.push('only REST lookups are allowed; use a Web Request node'); break
    case 'send_sms': if (!c.to || !c.body) out.push('enter who to text and the message'); break
    case 'condition':
      if (!c.variable) out.push('choose a variable')
      if (c.operator === 'regex') { try { new RegExp(c.value || '') } catch { out.push('pattern is not a regular expression') } }
      break
    case 'set_variable': if (!VAR_NAME.test(c.name || '')) out.push('variable names are letters, digits and _'); break
    case 'time_condition': if (!c.timeConditionId) out.push('choose a time condition'); break
    case 'transfer': dest(c.destType, c.destTarget, 'destination'); break
    default: {
      const t = NODE_TYPES[node.type]
      if (t?.destType) dest(t.destType, c[t.key], 'destination')
    }
  }
  return out
}

// Variables the engine sets, for condition / say / set pickers. Flow
// variables (set_variable names, web request results) are added by the
// editor.
export const BUILTIN_VARIABLES = [
  { name: 'caller_input', label: 'Keys the caller pressed' },
  { name: 'caller_id', label: 'Caller number' },
  { name: 'caller_name', label: 'Caller name' },
  { name: 'destination', label: 'Number dialled' },
  { name: 'ivr_name', label: 'This menu' },
  { name: 'time_condition', label: 'Last time condition result' },
]

export function flowVariables(nodes) {
  const names = new Map(BUILTIN_VARIABLES.map((v) => [v.name, v.label]))
  for (const n of nodes || []) {
    const c = n.config || {}
    if (n.type === 'set_variable' && c.name) names.set(c.name, `Set by ${n.label}`)
    if (n.type === 'web_request') {
      if (c.responseVar) names.set(c.responseVar, `Response of ${n.label}`)
      if (c.extractedVar) names.set(c.extractedVar, `From ${n.label}`)
    }
    if (n.type === 'database' && c.resultVar) names.set(c.resultVar, `Result of ${n.label}`)
    if (n.type === 'speech' && c.variable) names.set(c.variable, `Heard by ${n.label}`)
  }
  return [...names].map(([name, label]) => ({ name, label }))
}
