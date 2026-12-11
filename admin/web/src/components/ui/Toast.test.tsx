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
import { PreferencesProvider } from '../../app/preferences'
import { ToastProvider, useToast } from './Toast'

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
  root = undefined
  container = undefined
  localStorage.clear()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function ToastHarness() {
  const toast = useToast()
  return (
    <div>
      <button type="button" onClick={() => toast.success('Saved')}>
        trigger-success
      </button>
      <button type="button" onClick={() => toast.error('Failed')}>
        trigger-error
      </button>
      <button
        type="button"
        onClick={() => {
          toast.success('One')
          toast.success('Two')
          toast.success('Three')
          toast.success('Four')
          toast.success('Five')
        }}
      >
        trigger-many
      </button>
    </div>
  )
}

describe('ToastProvider', () => {
  it('auto-dismisses toasts and clears timers on manual close and unmount', () => {
    vi.useFakeTimers()
    localStorage.setItem('pixiu_locale', 'en-US')

    mount(
      <PreferencesProvider>
        <ToastProvider>
          <ToastHarness />
        </ToastProvider>
      </PreferencesProvider>,
    )

    const successBtn = container?.querySelectorAll('button')[0] as HTMLButtonElement
    act(() => {
      successBtn.click()
    })

    const viewport = container?.querySelector('section.toast-viewport')
    expect(viewport?.getAttribute('aria-label')).toBe('Notifications')
    expect(container?.querySelectorAll('output.toast-item')).toHaveLength(1)
    expect(container?.textContent).toContain('Saved')

    const closeBtn = container?.querySelector('button.toast-close') as HTMLButtonElement
    expect(closeBtn.getAttribute('aria-label')).toBe('Close notification')
    act(() => {
      closeBtn.click()
    })
    expect(container?.querySelectorAll('output.toast-item')).toHaveLength(0)
    expect(vi.getTimerCount()).toBe(0)

    const errorBtn = container?.querySelectorAll('button')[1] as HTMLButtonElement
    act(() => {
      errorBtn.click()
    })
    expect(container?.querySelector('output.toast-item.error')?.textContent).toContain('Failed')

    act(() => {
      vi.advanceTimersByTime(3600)
    })
    expect(container?.querySelectorAll('output.toast-item')).toHaveLength(0)

    act(() => {
      errorBtn.click()
    })
    expect(vi.getTimerCount()).toBe(1)
    act(() => {
      root?.unmount()
    })
    root = undefined
    expect(vi.getTimerCount()).toBe(0)
  })

  it('caps visible toasts at four and localizes aria labels in zh-CN', () => {
    vi.useFakeTimers()
    localStorage.setItem('pixiu_locale', 'zh-CN')

    mount(
      <PreferencesProvider>
        <ToastProvider>
          <ToastHarness />
        </ToastProvider>
      </PreferencesProvider>,
    )

    const manyBtn = container?.querySelectorAll('button')[2] as HTMLButtonElement
    act(() => {
      manyBtn.click()
    })

    const viewport = container?.querySelector('section.toast-viewport')
    expect(viewport?.getAttribute('aria-label')).toBe('通知')
    const outputs = Array.from(container?.querySelectorAll('output.toast-item') ?? [])
    expect(outputs).toHaveLength(4)
    expect(outputs.map((el) => el.textContent)).toEqual(['Two', 'Three', 'Four', 'Five'])
    expect(vi.getTimerCount()).toBe(4)
  })

  it('returns safe no-op helpers outside ToastProvider', () => {
    mount(<ToastHarness />)
    const successBtn = container?.querySelectorAll('button')[0] as HTMLButtonElement
    expect(() => {
      act(() => {
        successBtn.click()
      })
    }).not.toThrow()
    expect(container?.querySelector('section.toast-viewport')).toBeNull()
  })
})
