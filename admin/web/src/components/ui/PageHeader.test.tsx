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
import { PageHeader } from './PageHeader'

let root: Root | undefined
let container: HTMLDivElement | undefined

function renderHeader(node: React.ReactElement) {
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
  vi.unstubAllGlobals()
})

describe('PageHeader', () => {
  it('renders title, description, and actions when provided', () => {
    renderHeader(
      <PageHeader
        title="Clusters"
        description="Manage upstream service endpoints."
        actions={<button type="button">New cluster</button>}
      />,
    )

    expect(container?.querySelector('h1')?.textContent).toBe('Clusters')
    expect(container?.querySelector('p.muted')?.textContent).toBe(
      'Manage upstream service endpoints.',
    )
    expect(container?.querySelector('.page-head-actions button')?.textContent).toBe('New cluster')
  })

  it('omits optional description and actions containers when unset', () => {
    renderHeader(<PageHeader title="Overview" />)

    expect(container?.querySelector('h1')?.textContent).toBe('Overview')
    expect(container?.querySelector('p.muted')).toBeNull()
    expect(container?.querySelector('.page-head-actions')).toBeNull()
  })
})
