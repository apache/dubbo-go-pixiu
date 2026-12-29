/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import React, {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
} from 'react'
import type { Locale } from '../i18n'

export type Theme = 'dark' | 'light'

export const THEME_COLORS: Readonly<Record<Theme, string>> = {
  dark: '#0f1417',
  light: '#f4f6f8',
}

const THEME_STORAGE_KEY = 'pixiu_theme'
const LOCALE_STORAGE_KEY = 'pixiu_locale'

type PreferencesContextValue = {
  readonly theme: Theme
  readonly locale: Locale
  readonly setTheme: (theme: Theme) => void
  readonly toggleTheme: () => void
  readonly setLocale: (locale: Locale) => void
  readonly toggleLocale: () => void
}

const PreferencesContext = createContext<PreferencesContextValue | null>(null)

function readInitialTheme(): Theme {
  try {
    const saved = localStorage.getItem(THEME_STORAGE_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch {
    // Ignore storage access errors in restricted environments.
  }
  return 'dark'
}

function readInitialLocale(): Locale {
  try {
    const saved = localStorage.getItem(LOCALE_STORAGE_KEY)
    if (saved === 'zh-CN' || saved === 'en-US') return saved
  } catch {
    // Ignore storage access errors in restricted environments.
  }
  return 'zh-CN'
}

export function PreferencesProvider({ children }: { readonly children: React.ReactNode }) {
  const [theme, setTheme] = useState<Theme>(readInitialTheme)
  const [locale, setLocale] = useState<Locale>(readInitialLocale)

  useLayoutEffect(() => {
    document.documentElement.dataset.theme = theme
    const metaTheme = document.querySelector('meta[name="theme-color"]')
    if (metaTheme) {
      metaTheme.setAttribute('content', THEME_COLORS[theme])
    }
    try {
      localStorage.setItem(THEME_STORAGE_KEY, theme)
    } catch {
      // Ignore storage persistence errors.
    }
  }, [theme])

  useLayoutEffect(() => {
    document.documentElement.lang = locale
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, locale)
    } catch {
      // Ignore storage persistence errors.
    }
  }, [locale])

  const toggleTheme = useCallback(
    () => setTheme((current) => (current === 'dark' ? 'light' : 'dark')),
    [],
  )
  const toggleLocale = useCallback(
    () => setLocale((current) => (current === 'zh-CN' ? 'en-US' : 'zh-CN')),
    [],
  )

  const value = useMemo(
    () => ({ theme, locale, setTheme, toggleTheme, setLocale, toggleLocale }),
    [theme, locale, setTheme, toggleTheme, setLocale, toggleLocale],
  )

  return <PreferencesContext.Provider value={value}>{children}</PreferencesContext.Provider>
}

export function usePreferences(): PreferencesContextValue {
  const ctx = useContext(PreferencesContext)
  if (!ctx) {
    throw new Error('usePreferences must be used within PreferencesProvider')
  }
  return ctx
}

export function useOptionalLocale(): Locale {
  const ctx = useContext(PreferencesContext)
  return ctx ? ctx.locale : 'zh-CN'
}
