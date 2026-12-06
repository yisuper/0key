import { createContext, useContext, useMemo } from 'react'
import { de } from './locales/de'
import { en, type MessageKey, type Messages } from './locales/en'
import { ja } from './locales/ja'
import { ko } from './locales/ko'
import { ru } from './locales/ru'
import { tr } from './locales/tr'
import { zhCN } from './locales/zh-CN'
import { zhTW } from './locales/zh-TW'

export type { MessageKey, Messages }

export type LocaleCode = 'en' | 'zh-CN' | 'zh-TW' | 'de' | 'ja' | 'ko' | 'ru' | 'tr'
export type LanguagePref = 'auto' | LocaleCode

export interface LocaleMeta {
  code: LocaleCode
  nativeName: string
}

// Adding a new language only requires adding its file under ./locales and registering it below.
export const LOCALES: readonly LocaleMeta[] = [
  { code: 'zh-CN', nativeName: '简体中文' },
  { code: 'zh-TW', nativeName: '繁體中文' },
  { code: 'en', nativeName: 'English' },
  { code: 'de', nativeName: 'Deutsch' },
  { code: 'ja', nativeName: '日本語' },
  { code: 'ko', nativeName: '한국어' },
  { code: 'ru', nativeName: 'Русский' },
  { code: 'tr', nativeName: 'Türkçe' },
] as const

const CATALOG: Record<LocaleCode, Messages> = {
  en,
  'zh-CN': zhCN,
  'zh-TW': zhTW,
  de,
  ja,
  ko,
  ru,
  tr,
}

export function isLocaleCode(v: string): v is LocaleCode {
  return Object.prototype.hasOwnProperty.call(CATALOG, v)
}

export function normalizeLanguagePref(v?: string | null): LanguagePref {
  if (!v || v === 'auto') return 'auto'
  return isLocaleCode(v) ? v : 'auto'
}

export function resolveLocale(pref: LanguagePref, navLangs?: readonly string[]): LocaleCode {
  if (pref !== 'auto' && isLocaleCode(pref)) {
    return pref
  }
  const candidates = navLangs && navLangs.length > 0
    ? navLangs
    : typeof navigator !== 'undefined'
      ? (navigator.languages?.length ? navigator.languages : [navigator.language])
      : ['en']

  for (const raw of candidates) {
    if (!raw) continue
    const tag = raw.toLowerCase().replace('_', '-')
    if (tag.startsWith('zh')) {
      if (tag.includes('hant') || tag.includes('-tw') || tag.includes('-hk') || tag.includes('-mo')) {
        return 'zh-TW'
      }
      return 'zh-CN'
    }
    const base = tag.split('-')[0]
    if (base === 'de') return 'de'
    if (base === 'ja') return 'ja'
    if (base === 'ko') return 'ko'
    if (base === 'ru') return 'ru'
    if (base === 'tr') return 'tr'
    if (base === 'en') return 'en'
  }
  return 'en'
}

export type TranslateFn = (key: MessageKey, vars?: Record<string, string | number>) => string

export function createTranslator(locale: LocaleCode): TranslateFn {
  const dict = CATALOG[locale] || en
  return (key, vars) => {
    let text = dict[key] ?? en[key] ?? key
    if (vars) {
      for (const [k, v] of Object.entries(vars)) {
        text = text.replace(new RegExp(`\\{${k}\\}`, 'g'), String(v))
      }
    }
    return text
  }
}

interface I18nContextValue {
  language: LanguagePref
  locale: LocaleCode
  t: TranslateFn
}

const I18nContext = createContext<I18nContextValue>({
  language: 'auto',
  locale: 'en',
  t: createTranslator('en'),
})

export function I18nProvider({
  language,
  children,
}: {
  language: LanguagePref
  children: React.ReactNode
}) {
  const value = useMemo<I18nContextValue>(() => {
    const locale = resolveLocale(language)
    return { language, locale, t: createTranslator(locale) }
  }, [language])

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

export function useI18n(): I18nContextValue {
  return useContext(I18nContext)
}
