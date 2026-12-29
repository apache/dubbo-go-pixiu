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

import { act, useState } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, expect, it, vi } from 'vitest'
import type { AdminRouteBindingObject, RouteBindingParam } from '../../types/api'
import { RouteEditorContent } from './RouteBindingEditorSections'

let root: Root | undefined
let container: HTMLDivElement | undefined

afterEach(async () => {
  if (root) await act(async () => root?.unmount())
  container?.remove()
  root = undefined
  container = undefined
  vi.unstubAllGlobals()
})

function setInputValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set
  setter?.call(input, value)
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

function setSelectValue(select: HTMLSelectElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')?.set
  setter?.call(select, value)
  select.dispatchEvent(new Event('change', { bubbles: true }))
}

function createInitialRoute(): AdminRouteBindingObject {
  return {
    kind: 'AdminRouteBinding',
    metadata: { name: 'user-detail' },
    spec: {
      enabled: true,
      entry: { protocol: 'HTTP', method: 'GET', path: '/api/v1/users/:id' },
      backendRef: { type: 'registry', clusterName: '' },
      serviceSelection: {
        application: 'user-service',
        interface: 'org.apache.dubbo.UserService',
        version: '1.0.0',
        group: '',
      },
      invocation: {
        method: 'GetUser',
        timeout: '1s',
        parameters: [],
      },
    },
  }
}

function RouteParamsHarness({
  onChangeParams,
}: Readonly<{ onChangeParams: (params: RouteBindingParam[]) => void }>) {
  const [object, setObject] = useState<AdminRouteBindingObject>(createInitialRoute)

  const updateParams = (nextParams: RouteBindingParam[]) => {
    onChangeParams(nextParams)
    setObject((current) => ({
      ...current,
      spec: {
        ...current.spec,
        invocation: {
          ...current.spec.invocation,
          parameters: nextParams,
        },
      },
    }))
  }

  const noop = vi.fn()
  return (
    <RouteEditorContent
      isEnglish={false}
      loading={false}
      activeTab="form"
      mode="edit"
      object={object}
      busy=""
      diffData={null}
      needsSaveForDiff={false}
      previewYaml=""
      routeYaml=""
      yamlError=""
      yamlDefaultsApplied={false}
      options={{
        entryProtocols: ['HTTP'],
        httpMethods: ['GET', 'POST'],
        paramTypes: ['string', 'int'],
      }}
      issueMessage={() => ''}
      onNameChange={noop}
      onEntryChange={noop}
      onTargetChange={noop}
      onParamAdd={() =>
        updateParams([
          ...object.spec.invocation.parameters,
          { from: '', to: object.spec.invocation.parameters.length, type: 'string' },
        ])
      }
      onParamUpdate={(index, patch) =>
        updateParams(
          object.spec.invocation.parameters.map((param, paramIndex) =>
            paramIndex === index ? { ...param, ...patch } : param,
          ),
        )
      }
      onParamRemove={(index) =>
        updateParams(
          object.spec.invocation.parameters.filter((_, paramIndex) => paramIndex !== index),
        )
      }
      onEnabledChange={noop}
      onRefreshDiff={noop}
      onSaveAndDiff={noop}
      onApplyYaml={noop}
      onChangeYaml={noop}
      onPreview={noop}
      historyEntries={[]}
      historyLoading={false}
      canRollback={false}
      onRollback={noop}
    />
  )
}

it('keeps focus while continuously typing an HTTP parameter name after adding a row', async () => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  let latestParams: RouteBindingParam[] = []
  container = document.createElement('div')
  document.body.append(container)
  root = createRoot(container)

  await act(async () =>
    root?.render(
      <RouteParamsHarness
        onChangeParams={(params) => {
          latestParams = params
        }}
      />,
    ),
  )

  const addButton = container.querySelector<HTMLButtonElement>('.route-add-param')
  expect(addButton).not.toBeNull()
  await act(async () => addButton?.click())

  const nameInput = container.querySelector<HTMLInputElement>('input[aria-label="HTTP 参数名"]')
  expect(nameInput).not.toBeNull()
  if (!nameInput) return

  await act(async () => nameInput.focus())
  expect(document.activeElement).toBe(nameInput)

  const targetName = 'X-User-Id'
  let typed = ''
  for (const ch of targetName) {
    typed += ch
    await act(async () => setInputValue(nameInput, typed))
    const currentInput = container.querySelector<HTMLInputElement>(
      'input[aria-label="HTTP 参数名"]',
    )
    expect(currentInput).toBe(nameInput)
    expect(document.activeElement).toBe(nameInput)
    expect(nameInput.value).toBe(typed)
  }

  expect(latestParams).toEqual([{ from: 'queryStrings.X-User-Id', to: 0, type: 'string' }])

  const kindSelect = container.querySelector<HTMLSelectElement>(
    'select[aria-label="HTTP 来源类型"]',
  )
  expect(kindSelect).not.toBeNull()
  if (!kindSelect) return
  await act(async () => setSelectValue(kindSelect, 'headers'))
  expect(latestParams).toEqual([{ from: 'headers.X-User-Id', to: 0, type: 'string' }])

  await act(async () => nameInput.focus())
  await act(async () => setInputValue(nameInput, 'X-User-Id-V2'))
  expect(document.activeElement).toBe(nameInput)
  expect(latestParams).toEqual([{ from: 'headers.X-User-Id-V2', to: 0, type: 'string' }])
})
