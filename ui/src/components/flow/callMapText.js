// Words for the steps of the call map, shared by the diagram, its side
// panel and the list.
import { formatPhoneNumber } from '../../utils/formatters'
import { mapType } from './callMapTypes'

const isPhone = (n) => /^\+?\d{7,}$/.test(n || '')
const phone = (n) => (isPhone(n) ? formatPhoneNumber(n) : n)

export function nodeTitle(n) {
  if (n.type === 'number' || n.type === 'external') return phone(n.number) || n.label
  return n.label || `${mapType(n.type).label} ${n.number || ''}`.trim()
}

export function nodeSub(n) {
  if (n.type === 'number') return n.label || 'Inbound number'
  if (n.type === 'hangup' || n.type === 'dialed' || n.type === 'number_group') return ''
  const type = mapType(n.type).label
  const sub = n.number && n.type !== 'external' ? `${type} ${n.number}` : type
  return sub === nodeTitle(n) ? '' : sub
}

// One line on the card; the side panel has everything.
export function nodeInfo(n) {
  if (n.members?.length) {
    const names = n.members.slice(0, 2).map((m) => (m.type === 'external' ? phone(m.label) : m.label))
    const more = n.members.length - names.length
    return `${n.type === 'number_group' ? '' : 'Rings '}${names.join(', ')}${more > 0 ? ` +${more}` : ''}`
  }
  const d = n.details || []
  if (!d.length) return ''
  return d.length > 1 ? `${d[0]} +${d.length - 1}` : d[0]
}
