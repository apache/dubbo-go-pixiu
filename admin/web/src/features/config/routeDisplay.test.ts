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

import { describe, expect, it } from 'vitest'
import {
  classifyDiffChange,
  classifyRouteLifecycle,
  describeRouteDiffPath,
  formatParamSource,
  parseParamSource,
  splitPathSegments,
} from './routeDisplay'

describe('routeDisplay helpers', () => {
  it('classifies route lifecycle combinations clearly', () => {
    expect(
      classifyRouteLifecycle(
        { draftRevision: 2, publishedRevision: 2, publishedExists: true, dirty: false },
        true,
        'zh-CN',
      ),
    ).toMatchObject({ tone: 'enabled', primary: '运行中', dirtyTag: null, filterBucket: 'Active' })

    expect(
      classifyRouteLifecycle(
        { draftRevision: 3, publishedRevision: 2, publishedExists: true, dirty: true },
        true,
        'zh-CN',
      ),
    ).toMatchObject({
      tone: 'enabled',
      primary: '运行中',
      dirtyTag: '待发布更新',
      filterBucket: 'Pending',
    })

    expect(
      classifyRouteLifecycle(
        { draftRevision: 1, publishedRevision: 0, publishedExists: false, dirty: true },
        null,
        'en-US',
      ),
    ).toMatchObject({
      tone: 'draft',
      primary: 'Draft only',
      dirtyTag: null,
      filterBucket: 'Pending',
    })

    expect(
      classifyRouteLifecycle(
        { draftRevision: 2, publishedRevision: 2, publishedExists: true, dirty: false },
        false,
        'zh-CN',
      ),
    ).toMatchObject({
      tone: 'disabled',
      primary: '已停用',
      dirtyTag: null,
      filterBucket: 'Disabled',
    })
  })

  it('splits route paths and highlights parameter tokens', () => {
    expect(splitPathSegments('/api/v1/users/:id/orders/{orderId}')).toEqual([
      { text: '/api/v1/users/', isParam: false },
      { text: ':id', isParam: true },
      { text: '/orders/', isParam: false },
      { text: '{orderId}', isParam: true },
    ])
  })

  it('maps diff paths and classifies change kinds', () => {
    expect(describeRouteDiffPath('spec.invocation.timeout', false)).toBe('超时时间')
    expect(describeRouteDiffPath('spec.invocation.parameters[0].from', false)).toBe(
      '参数 #1 · HTTP 来源',
    )
    expect(classifyDiffChange({ path: 'a', before: null, after: '1s' })).toBe('added')
    expect(classifyDiffChange({ path: 'a', before: '1s', after: '2s' })).toBe('modified')
    expect(classifyDiffChange({ path: 'a', before: '1s', after: '' })).toBe('removed')
  })

  it('parses and formats guided HTTP parameter sources without losing custom expressions', () => {
    expect(parseParamSource('uri.id')).toEqual({ kind: 'uri', key: 'id' })
    expect(parseParamSource('queryStrings.page')).toEqual({ kind: 'queryStrings', key: 'page' })
    expect(parseParamSource('custom.expr')).toEqual({ kind: 'custom', key: 'custom.expr' })
    expect(formatParamSource('headers', 'X-User-Id')).toBe('headers.X-User-Id')
    expect(formatParamSource('custom', 'raw.value')).toBe('raw.value')
  })
})
