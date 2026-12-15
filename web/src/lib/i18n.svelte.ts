import vi from './vi.json'

export type Language = 'vi' | 'en'
const storageKey = '9router-language'
const vietnamese: Readonly<Record<string, string>> = vi

function savedLanguage(): Language {
  try {
    if (typeof localStorage !== 'undefined' && localStorage.getItem(storageKey) === 'en') return 'en'
  } catch {
    // A restricted browser can still change language for the current page.
  }
  return 'vi'
}

let current = $state<Language>(savedLanguage())

export function language(): Language {
  return current
}

export function locale(): 'vi-VN' | 'en-US' {
  return current === 'vi' ? 'vi-VN' : 'en-US'
}

export function applyLanguage(): void {
  document.documentElement.lang = current
}

export function setLanguage(value: Language): void {
  current = value
  applyLanguage()
  try {
    localStorage.setItem(storageKey, value)
  } catch {
    // Keep the in-memory preference when storage is unavailable.
  }
}

export function t(message: string, values?: Record<string, string | number>): string {
  const text = current === 'vi' && Object.hasOwn(vietnamese, message) ? vietnamese[message] : message
  return values ? text.replace(/\{(\w+)\}/g, (match, name) => String(values[name] ?? match)) : text
}
