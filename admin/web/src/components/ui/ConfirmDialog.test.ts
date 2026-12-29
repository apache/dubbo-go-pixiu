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

import { describe, expect, it, vi } from 'vitest'
import {
  closeModalDialog,
  getDialogFocusableElements,
  handleDialogKeyDown,
  openModalDialog,
} from './ConfirmDialog'

function makeFocusable(options?: { disabled?: boolean; tabIndex?: number; isConnected?: boolean }) {
  return {
    disabled: options?.disabled ?? false,
    tabIndex: options?.tabIndex ?? 0,
    isConnected: options?.isConnected ?? true,
    focus: vi.fn(),
  }
}

describe('ConfirmDialog modal focus management', () => {
  it('calls showModal() and focuses the initial cancel button on open', () => {
    const dialog = {
      open: false,
      showModal: vi.fn(function (this: { open: boolean }) {
        this.open = true
      }),
      focus: vi.fn(),
    }
    const cancelBtn = makeFocusable()

    openModalDialog(dialog, cancelBtn)

    expect(dialog.showModal).toHaveBeenCalledTimes(1)
    expect(dialog.open).toBe(true)
    expect(cancelBtn.focus).toHaveBeenCalledTimes(1)
    expect(dialog.focus).not.toHaveBeenCalled()
  })

  it('falls back to focusing the dialog when initial focus target is disabled', () => {
    const dialog = {
      open: false,
      showModal: vi.fn(function (this: { open: boolean }) {
        this.open = true
      }),
      focus: vi.fn(),
    }
    const disabledCancel = makeFocusable({ disabled: true })

    openModalDialog(dialog, disabledCancel)

    expect(dialog.showModal).toHaveBeenCalledTimes(1)
    expect(disabledCancel.focus).not.toHaveBeenCalled()
    expect(dialog.focus).toHaveBeenCalledTimes(1)
  })

  it('traps Tab and Shift+Tab within dialog focusable controls', () => {
    const cancelBtn = makeFocusable()
    const confirmBtn = makeFocusable()
    const onCancel = vi.fn()

    // Tab on last button wraps to first button
    const tabFromLast = { key: 'Tab', shiftKey: false, preventDefault: vi.fn() }
    handleDialogKeyDown(tabFromLast, {
      busy: false,
      onCancel,
      focusables: [cancelBtn, confirmBtn],
      activeElement: confirmBtn,
    })
    expect(tabFromLast.preventDefault).toHaveBeenCalledTimes(1)
    expect(cancelBtn.focus).toHaveBeenCalledTimes(1)

    // Shift+Tab on first button wraps to last button
    const shiftTabFromFirst = { key: 'Tab', shiftKey: true, preventDefault: vi.fn() }
    handleDialogKeyDown(shiftTabFromFirst, {
      busy: false,
      onCancel,
      focusables: [cancelBtn, confirmBtn],
      activeElement: cancelBtn,
    })
    expect(shiftTabFromFirst.preventDefault).toHaveBeenCalledTimes(1)
    expect(confirmBtn.focus).toHaveBeenCalledTimes(1)

    // Tab when activeElement is outside dialog moves focus back inside
    const outsideTrigger = makeFocusable()
    const tabFromOutside = { key: 'Tab', shiftKey: false, preventDefault: vi.fn() }
    handleDialogKeyDown(tabFromOutside, {
      busy: false,
      onCancel,
      focusables: [cancelBtn, confirmBtn],
      activeElement: outsideTrigger,
    })
    expect(tabFromOutside.preventDefault).toHaveBeenCalledTimes(1)
    expect(cancelBtn.focus).toHaveBeenCalledTimes(2)
  })

  it('handles Escape according to busy state', () => {
    const onCancel = vi.fn()

    const escBusy = { key: 'Escape', shiftKey: false, preventDefault: vi.fn() }
    handleDialogKeyDown(escBusy, {
      busy: true,
      onCancel,
      focusables: [],
      activeElement: null,
    })
    expect(escBusy.preventDefault).toHaveBeenCalledTimes(1)
    expect(onCancel).not.toHaveBeenCalled()

    const escIdle = { key: 'Escape', shiftKey: false, preventDefault: vi.fn() }
    handleDialogKeyDown(escIdle, {
      busy: false,
      onCancel,
      focusables: [],
      activeElement: null,
    })
    expect(escIdle.preventDefault).toHaveBeenCalledTimes(1)
    expect(onCancel).toHaveBeenCalledTimes(1)
  })

  it('closes the native dialog and restores focus to the trigger element', () => {
    const triggerBtn = makeFocusable({ isConnected: true })
    const dialog = {
      open: true,
      close: vi.fn(function (this: { open: boolean }) {
        this.open = false
      }),
      focus: vi.fn(),
    }

    closeModalDialog(dialog, triggerBtn)

    expect(dialog.close).toHaveBeenCalledTimes(1)
    expect(dialog.open).toBe(false)
    expect(triggerBtn.focus).toHaveBeenCalledTimes(1)
  })

  it('skips restoring focus when previous element is detached', () => {
    const detachedBtn = makeFocusable({ isConnected: false })
    const dialog = {
      open: true,
      close: vi.fn(),
      focus: vi.fn(),
    }

    closeModalDialog(dialog, detachedBtn)

    expect(dialog.close).toHaveBeenCalledTimes(1)
    expect(detachedBtn.focus).not.toHaveBeenCalled()
  })

  it('filters out disabled and negative-tabIndex elements from focusable list', () => {
    const cancelBtn = makeFocusable()
    const disabledBtn = makeFocusable({ disabled: true })
    const backdropBtn = makeFocusable({ tabIndex: -1 })
    const confirmBtn = makeFocusable()

    const panel = {
      querySelectorAll: () => [cancelBtn, disabledBtn, backdropBtn, confirmBtn],
    }

    expect(getDialogFocusableElements(panel)).toEqual([cancelBtn, confirmBtn])
  })
})
