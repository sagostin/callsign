import { locale } from '@/services/locale'

// A phone number to read. North American ones are grouped; others are shown
// as they are, since each country groups its own way.
export const formatPhoneNumber = (phoneNumber) => {
    if (!phoneNumber) return ''
    const number = String(phoneNumber).trim()
    const digits = number.replace(/\D/g, '')
    const grouped = (n) => `(${n.slice(0, 3)}) ${n.slice(3, 6)}-${n.slice(6)}`

    if (digits.length === 11 && digits.startsWith('1')) return `+1 ${grouped(digits.slice(1))}`
    if (number.startsWith('+')) return number
    if (digits.length === 10 && locale.calling_code === '1') return grouped(digits)
    // Eleven digits or more that don't start with 0 have a country code
    return digits.length >= 11 && !digits.startsWith('0') ? `+${digits}` : number
}

export const formatTime = (seconds) => {
    if (!seconds) return '0:00'
    const m = Math.floor(seconds / 60)
    const s = Math.floor(seconds % 60)
    return `${m}:${s < 10 ? '0' : ''}${s}`
}
