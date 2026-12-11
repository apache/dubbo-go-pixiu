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

import React, { createContext, useCallback, useContext, useMemo, useRef, useState } from 'react'
import { AlertCircle, CheckCircle2, X } from 'lucide-react'

export type ToastTone = 'success' | 'error'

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
  const [items, setItems] = useState<ToastItem[]>([])
  const nextId = useRef(1)

  const dismiss = useCallback((id: number) => {
    setItems((current) => current.filter((item) => item.id !== id))
  }, [])

  const push = useCallback(
    (tone: ToastTone, text: string) => {
      const id = nextId.current++
      setItems((current) => [...current.slice(-3), { id, tone, text }])
      window.setTimeout(() => dismiss(id), 3600)
    },
    [dismiss],
  )

  const value = useMemo<ToastContextValue>(
    () => ({
      push,
      success: (text: string) => push('success', text),
      error: (text: string) => push('error', text),
    }),
    [push],
  )

  return (
    <ToastContext.Provider value={value}>
      {children}
      {items.length > 0 && (
        <section className="toast-viewport" aria-live="polite" aria-label="Notifications">
          {items.map((item) => (
            <output className={`toast-item ${item.tone}`} key={item.id}>
              {item.tone === 'success' ? <CheckCircle2 size={16} /> : <AlertCircle size={16} />}
              <span>{item.text}</span>
              <button
                type="button"
                className="toast-close"
                aria-label="Close notification"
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
