// 轻量多语言：以中文源文案为 key 的扁平词典，切换语言即时响应并持久化。
// 新增文案直接写 t('中文原文')；动态参数使用 {name} 占位并在三份词典登记译文。
import { ref } from 'vue'

import { en } from './messages/en'
import { fr } from './messages/fr'
import { ru } from './messages/ru'

export type Locale = 'zh-CN' | 'en' | 'ru' | 'fr'

export interface LocaleOption {
  code: Locale
  label: string
  htmlLang: string
}

export const LOCALE_OPTIONS: LocaleOption[] = [
  { code: 'zh-CN', label: '简体中文', htmlLang: 'zh-CN' },
  { code: 'en', label: 'English', htmlLang: 'en' },
  { code: 'ru', label: 'Русский', htmlLang: 'ru' },
  { code: 'fr', label: 'Français', htmlLang: 'fr' },
]

const STORAGE_KEY = 'proxy-ui-locale'
const dictionaries: Record<Exclude<Locale, 'zh-CN'>, Record<string, string>> = { en, ru, fr }

function isLocale(value: unknown): value is Locale {
  return LOCALE_OPTIONS.some((item) => item.code === value)
}

function detectLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (isLocale(saved)) return saved
  } catch {
    // localStorage 不可用时回落浏览器语言
  }
  const browser = typeof navigator !== 'undefined' ? navigator.language || '' : ''
  const lower = browser.toLowerCase()
  if (lower.startsWith('zh')) return 'zh-CN'
  if (lower.startsWith('en')) return 'en'
  if (lower.startsWith('ru')) return 'ru'
  if (lower.startsWith('fr')) return 'fr'
  return 'zh-CN'
}

export const locale = ref<Locale>(detectLocale())

function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template
  return template.replace(/\{(\w+)\}/g, (match, key: string) =>
    key in params ? String(params[key]) : match,
  )
}

/** 取当前语言译文；未提供译文时回落中文源文案，并替换 {name} 占位 */
export function t(key: string, params?: Record<string, string | number>): string {
  const dict = locale.value === 'zh-CN' ? undefined : dictionaries[locale.value]
  const text = dict?.[key] ?? key
  return interpolate(text, params)
}

function applyHtmlLang(): void {
  if (typeof document === 'undefined') return
  const option = LOCALE_OPTIONS.find((item) => item.code === locale.value)
  document.documentElement.lang = option?.htmlLang ?? 'zh-CN'
}

/** 入口（main.ts）mount 前调用：同步 html lang */
export function initI18n(): void {
  applyHtmlLang()
}

/** 切换语言：即时生效并持久化 */
export function setLocale(next: Locale): void {
  locale.value = next
  applyHtmlLang()
  try {
    localStorage.setItem(STORAGE_KEY, next)
  } catch {
    // 隐私模式等不可写场景忽略持久化
  }
}


