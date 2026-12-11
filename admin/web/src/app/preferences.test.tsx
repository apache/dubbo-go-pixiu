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

// @vitest-environment happy-dom

import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PreferencesProvider, THEME_COLORS, usePreferences } from './preferences'

let root: Root | undefined
let container: HTMLDivElement | undefined

function mount(node: React.ReactElement) {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root?.render(node)
  })
}

afterEach(() => {
  if (root) {
    act(() => {
      root?.unmount()
    })
  }
  container?.remove()
  document.querySelector('meta[name="theme-color"]')?.remove()
  root = undefined
  container = undefined
  localStorage.clear()
  vi.unstubAllGlobals()
})

function PreferencesHarness() {
  const { theme, locale, toggleTheme, toggleLocale } = usePreferences()
  return (
    <div>
      <span data-testid="state">{`${theme}:${locale}`}</span>
      <button type="button" onClick={toggleTheme}>
        toggle-theme
      </button>
      <button type="button" onClick={toggleLocale}>
        toggle-locale
      </button>
    </div>
  )
}

describe('PreferencesProvider', () => {
  it('syncs theme, theme-color meta, lang attribute, and localStorage', () => {
    const meta = document.createElement('meta')
    meta.name = 'theme-color'
    meta.content = '#000000'
    document.head.appendChild(meta)

    mount(
      <PreferencesProvider>
        <PreferencesHarness />
      </PreferencesProvider>,
    )

    expect(container?.querySelector('[data-testid="state"]')?.textContent).toBe('dark:zh-CN')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(document.documentElement.lang).toBe('zh-CN')
    expect(meta.getAttribute('content')).toBe(THEME_COLORS.dark)
    expect(localStorage.getItem('pixiu_theme')).toBe('dark')
    expect(localStorage.getItem('pixiu_locale')).toBe('zh-CN')

    const buttons = container?.querySelectorAll('button')
    act(() => {
      buttons?.[0].click()
      buttons?.[1].click()
    })

    expect(container?.querySelector('[data-testid="state"]')?.textContent).toBe('light:en-US')
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(document.documentElement.lang).toBe('en-US')
    expect(meta.getAttribute('content')).toBe(THEME_COLORS.light)
    expect(localStorage.getItem('pixiu_theme')).toBe('light')
    expect(localStorage.getItem('pixiu_locale')).toBe('en-US')
  })

  it('restores saved preferences and ignores invalid stored values', () => {
    localStorage.setItem('pixiu_theme', 'light')
    localStorage.setItem('pixiu_locale', 'en-US')

    mount(
      <PreferencesProvider>
        <PreferencesHarness />
      </PreferencesProvider>,
    )

    expect(container?.querySelector('[data-testid="state"]')?.textContent).toBe('light:en-US')

    act(() => {
      root?.unmount()
    })
    root = undefined
    localStorage.setItem('pixiu_theme', 'invalid')
    localStorage.setItem('pixiu_locale', 'fr-FR')

    mount(
      <PreferencesProvider>
        <PreferencesHarness />
      </PreferencesProvider>,
    )

    expect(container?.querySelector('[data-testid="state"]')?.textContent).toBe('dark:zh-CN')
  })
})
