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
import { afterEach, expect, it, vi } from 'vitest'
import { ClusterLifecyclePage } from './ClusterLifecyclePage'

const incompleteDraft = {
  id: 'a'.repeat(32),
  object: { kind: 'AdminCluster', metadata: { name: '' }, spec: null },
  revision: 2,
}

let root: Root | undefined
let container: HTMLDivElement | undefined

afterEach(async () => {
  if (root) await act(async () => root?.unmount())
  container?.remove()
  root = undefined
  container = undefined
  vi.unstubAllGlobals()
})

it('shows an incomplete draft returned by the API and keeps its edits safe from Refresh', async () => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  const response = (data: unknown) =>
    new Response(JSON.stringify({ code: '10001', data }), { status: 200 })
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), 'http://localhost').pathname
    switch (path) {
      case '/config/api/cluster/list':
        return response([])
      case '/config/api/cluster/draft/list':
        return response([incompleteDraft])
      case '/config/api/cluster/schema':
        return response([{ kind: 'AdminCluster', fields: { type: { enum: ['Static'] } } }])
      case '/config/api/cluster/draft/detail':
        return response(incompleteDraft)
      case '/config/api/cluster/status':
        return response({ id: incompleteDraft.id, draftExists: true, publishedExists: false })
      case '/config/api/cluster/diff':
        return response({ id: incompleteDraft.id, draft: incompleteDraft, changes: [] })
      case '/config/api/cluster/history':
        return response([])
      default:
        throw new Error(`Unexpected API request: ${path}`)
    }
  })
  vi.stubGlobal('fetch', fetchMock)
  container = document.createElement('div')
  document.body.append(container)
  root = createRoot(container)

  await act(async () => root?.render(<ClusterLifecyclePage locale="zh-CN" />))
  const row = container.querySelector('tbody tr')
  expect(row?.textContent).toContain('未命名草稿')
  expect(row?.querySelectorAll('td')[1].textContent).toBe('—')
  expect(row?.querySelectorAll('td')[2].textContent).toBe('—:—')

  const edit = row?.querySelector<HTMLButtonElement>('button')
  await act(async () => edit?.click())
  const discoveryType = container.querySelector<HTMLSelectElement>('#cluster-spec-type')
  expect(discoveryType?.value).toBe('')
  const refresh = [...container.querySelectorAll('button')].find(
    (button) => button.textContent === '刷新',
  )
  expect(refresh?.disabled).toBe(false)

  await act(async () => {
    if (!discoveryType) return
    discoveryType.value = 'Static'
    discoveryType.dispatchEvent(new Event('change', { bubbles: true }))
  })
  expect(discoveryType?.value).toBe('Static')
  expect(refresh?.disabled).toBe(true)
  expect(
    fetchMock.mock.calls.some(([input]) =>
      String(input).includes('/config/api/cluster/draft/list'),
    ),
  ).toBe(true)
})
