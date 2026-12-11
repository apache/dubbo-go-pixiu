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
import { computeYamlDiff } from './yamlDiff'

describe('computeYamlDiff', () => {
  it('marks all lines as additions for a first publication', () => {
    const diff = computeYamlDiff('', 'kind: AdminRouteBinding\nmetadata:\n  name: demo\n')
    expect(diff.additions).toBe(3)
    expect(diff.deletions).toBe(0)
    expect(diff.lines.every((line) => line.type === 'add')).toBe(true)
    expect(diff.lines[0]).toEqual({
      type: 'add',
      oldLine: null,
      newLine: 1,
      text: 'kind: AdminRouteBinding',
    })
  })

  it('marks all lines as removals for a deletion snapshot', () => {
    const diff = computeYamlDiff('kind: AdminRouteBinding\nspec:\n  enabled: true\n', '')
    expect(diff.additions).toBe(0)
    expect(diff.deletions).toBe(3)
    expect(diff.lines.every((line) => line.type === 'remove')).toBe(true)
  })

  it('computes accurate line-level additions, removals, and line numbers', () => {
    const before = [
      'spec:',
      '  invocation:',
      '    method: GetOrder',
      '    timeout: 1s',
      '    parameters: []',
    ].join('\n')
    const after = [
      'spec:',
      '  invocation:',
      '    method: GetOrder',
      '    timeout: 2s',
      '    parameters: []',
    ].join('\n')

    const diff = computeYamlDiff(before, after)
    expect(diff.additions).toBe(1)
    expect(diff.deletions).toBe(1)
    expect(diff.lines.find((line) => line.type === 'remove')).toEqual({
      type: 'remove',
      oldLine: 4,
      newLine: null,
      text: '    timeout: 1s',
    })
    expect(diff.lines.find((line) => line.type === 'add')).toEqual({
      type: 'add',
      oldLine: null,
      newLine: 4,
      text: '    timeout: 2s',
    })
  })

  it('folds long unchanged context blocks around a change', () => {
    const before = Array.from({ length: 18 }, (_, i) => `line_${i + 1}: val`)
    const after = [...before]
    after[14] = 'line_15: changed'

    const diff = computeYamlDiff(before.join('\n'), after.join('\n'), 2)
    expect(diff.chunks.some((chunk) => chunk.kind === 'folded')).toBe(true)
    const folded = diff.chunks.find((chunk) => chunk.kind === 'folded')
    expect(folded?.lines.length).toBeGreaterThan(5)
  })
})
