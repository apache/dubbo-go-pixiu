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
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import { AlertCircle, CheckCircle2, X } from 'lucide-react'
import { useOptionalLocale } from '../../app/preferences'
import { pickText } from '../../i18n'

export type ToastTone = 'success' | 'error'

const TOAST_DURATION_MS = 3600
const MAX_VISIBLE_TOASTS = 4

type ToastItem = {
  readonly id: number
  readonly tone: ToastTone
  readonly text: string
}

type ToastContextValue = {
  readonly push: (tone: ToastTone, text: string) => void
  readonly success: (text: string) => void
  readonly error: (text: string) => void
}

const ToastContext = createContext<ToastContextValue | null>(null)

export function ToastProvider({ children }: { readonly children: React.ReactNode }) {
  const locale = useOptionalLocale()
  const [items, setItems] = useState<ToastItem[]>([])
  const nextId = useRef(1)
  const timers = useRef<Map<number, number>>(new Map())

  const clearTimer = useCallback((id: number) => {
    const timer = timers.current.get(id)
    if (timer !== undefined) {
      window.clearTimeout(timer)
      timers.current.delete(id)
    }
  }, [])

  const dismiss = useCallback(
    (id: number) => {
      clearTimer(id)
      setItems((current) => current.filter((item) => item.id !== id))
    },
    [clearTimer],
  )

  useEffect(() => {
    const activeTimers = timers.current
    return () => {
      activeTimers.forEach((timer) => window.clearTimeout(timer))
      activeTimers.clear()
    }
  }, [])

  const push = useCallback(
    (tone: ToastTone, text: string) => {
      const id = nextId.current++
      setItems((current) => {
        const overflowCount = Math.max(0, current.length + 1 - MAX_VISIBLE_TOASTS)
        for (let i = 0; i < overflowCount; i++) {
          clearTimer(current[i].id)
        }
        return [...current.slice(overflowCount), { id, tone, text }]
      })
      const timer = window.setTimeout(() => dismiss(id), TOAST_DURATION_MS)
      timers.current.set(id, timer)
    },
    [clearTimer, dismiss],
  )

  const value = useMemo<ToastContextValue>(
    () => ({
      push,
      success: (text: string) => push('success', text),
      error: (text: string) => push('error', text),
    }),
    [push],
  )

  const regionLabel = pickText(locale, '通知', 'Notifications')
  const closeLabel = pickText(locale, '关闭通知', 'Close notification')

  return (
    <ToastContext.Provider value={value}>
      {children}
      {items.length > 0 && (
        <section className="toast-viewport" aria-live="polite" aria-label={regionLabel}>
          {items.map((item) => (
            <output className={`toast-item ${item.tone}`} key={item.id}>
              {item.tone === 'success' ? <CheckCircle2 size={16} /> : <AlertCircle size={16} />}
              <span>{item.text}</span>
              <button
                type="button"
                className="toast-close"
                aria-label={closeLabel}
                onClick={() => dismiss(item.id)}
              >
                <X size={14} />
              </button>
            </output>
          ))}
        </section>
      )}
    </ToastContext.Provider>
  )
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext)
  if (!ctx) {
    return {
      push: () => undefined,
      success: () => undefined,
      error: () => undefined,
    }
  }
  return ctx
}
