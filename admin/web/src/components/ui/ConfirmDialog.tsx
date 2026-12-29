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

import { useEffect, useId, useRef } from 'react'
import type { KeyboardEvent as ReactKeyboardEvent, SyntheticEvent } from 'react'
import { AlertTriangle } from 'lucide-react'
import type { Locale } from '../../i18n'

type FocusableTarget = {
  readonly disabled?: boolean
  readonly tabIndex?: number
  readonly isConnected?: boolean
  focus: () => void
}

type ModalDialogElement = {
  readonly open: boolean
  showModal?: () => void
  close?: () => void
  focus: () => void
}

type KeyLikeEvent = {
  readonly key: string
  readonly shiftKey: boolean
  preventDefault: () => void
}

export function getDialogFocusableElements(
  panel: { querySelectorAll: (selector: string) => ArrayLike<unknown> } | null,
): FocusableTarget[] {
  if (!panel) return []
  const nodes = Array.from(
    panel.querySelectorAll(
      'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  )
  return nodes.filter((node): node is FocusableTarget => {
    if (!node || typeof node !== 'object') return false
    const candidate = node as FocusableTarget
    if (candidate.disabled) return false
    if (typeof candidate.tabIndex === 'number' && candidate.tabIndex < 0) return false
    return typeof candidate.focus === 'function'
  })
}

export function openModalDialog(
  dialog: ModalDialogElement | null,
  initialFocus: FocusableTarget | null,
): void {
  if (!dialog) return
  if (!dialog.open && typeof dialog.showModal === 'function') {
    dialog.showModal()
  }
  if (initialFocus && !initialFocus.disabled) {
    initialFocus.focus()
    return
  }
  dialog.focus()
}

export function closeModalDialog(
  dialog: ModalDialogElement | null,
  previousFocus: FocusableTarget | null,
): void {
  if (dialog?.open && typeof dialog.close === 'function') {
    dialog.close()
  }
  if (previousFocus && previousFocus.isConnected !== false) {
    previousFocus.focus()
  }
}

export function handleDialogKeyDown(
  event: KeyLikeEvent,
  options: {
    readonly busy: boolean
    readonly onCancel: () => void
    readonly focusables: readonly FocusableTarget[]
    readonly activeElement: unknown
  },
): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    if (!options.busy) {
      options.onCancel()
    }
    return
  }

  if (event.key !== 'Tab') return

  const { focusables, activeElement } = options
  if (focusables.length === 0) {
    event.preventDefault()
    return
  }

  const first = focusables[0]
  const last = focusables[focusables.length - 1]
  const currentIndex = focusables.indexOf(activeElement as FocusableTarget)

  if (event.shiftKey) {
    if (currentIndex <= 0) {
      event.preventDefault()
      last.focus()
    }
    return
  }

  if (currentIndex === -1 || currentIndex >= focusables.length - 1) {
    event.preventDefault()
    first.focus()
  }
}

type ConfirmDialogProps = {
  readonly open: boolean
  readonly locale?: Locale
  readonly title: string
  readonly description?: string
  readonly confirmLabel?: string
  readonly cancelLabel?: string
  readonly tone?: 'danger' | 'primary'
  readonly busy?: boolean
  readonly onConfirm: () => void
  readonly onCancel: () => void
}

export function ConfirmDialog({
  open,
  locale = 'zh-CN',
  title,
  description,
  confirmLabel,
  cancelLabel,
  tone = 'danger',
  busy = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const dialogRef = useRef<HTMLDialogElement | null>(null)
  const panelRef = useRef<HTMLDivElement | null>(null)
  const cancelButtonRef = useRef<HTMLButtonElement | null>(null)
  const previousFocusRef = useRef<HTMLElement | null>(null)
  const titleId = useId()
  const descId = useId()

  useEffect(() => {
    const dialog = dialogRef.current
    if (!open) return

    previousFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null
    openModalDialog(dialog, cancelButtonRef.current)

    return () => {
      const previousFocus = previousFocusRef.current
      previousFocusRef.current = null
      closeModalDialog(dialog, previousFocus)
    }
  }, [open])

  if (!open) return null

  const isEnglish = locale === 'en-US'
  const resolvedCancel = cancelLabel || (isEnglish ? 'Cancel' : '取消')
  const resolvedConfirm = confirmLabel || (isEnglish ? 'Confirm' : '确认')
  const resolvedDesc =
    description ||
    (isEnglish ? 'This action cannot be undone.' : '此操作无法撤销，请确认后再继续。')

  const handleNativeCancel = (event: SyntheticEvent<HTMLDialogElement>) => {
    event.preventDefault()
    if (!busy) onCancel()
  }

  const handleKeyDown = (event: ReactKeyboardEvent<HTMLDialogElement>) => {
    handleDialogKeyDown(event, {
      busy,
      onCancel,
      focusables: getDialogFocusableElements(panelRef.current),
      activeElement: document.activeElement,
    })
  }

  return (
    <dialog
      ref={dialogRef}
      tabIndex={-1}
      className="drawer-backdrop modal-backdrop"
      aria-modal="true"
      aria-labelledby={titleId}
      aria-describedby={descId}
      onCancel={handleNativeCancel}
      onKeyDown={handleKeyDown}
    >
      <button
        type="button"
        tabIndex={-1}
        aria-hidden="true"
        className="drawer-backdrop-dismiss"
        disabled={busy}
        onClick={onCancel}
      />
      <div ref={panelRef} className="confirm-dialog">
        <div className="confirm-dialog-head">
          <div className={`confirm-dialog-icon${tone === 'primary' ? ' primary' : ''}`}>
            <AlertTriangle size={18} />
          </div>
          <div>
            <h3 id={titleId}>{title}</h3>
            <p id={descId}>{resolvedDesc}</p>
          </div>
        </div>
        <div className="confirm-dialog-actions">
          <button
            ref={cancelButtonRef}
            type="button"
            className="secondary"
            disabled={busy}
            onClick={onCancel}
          >
            {resolvedCancel}
          </button>
          <button
            type="button"
            className={tone === 'danger' ? 'danger-btn' : 'primary'}
            disabled={busy}
            onClick={onConfirm}
          >
            {resolvedConfirm}
          </button>
        </div>
      </div>
    </dialog>
  )
}
