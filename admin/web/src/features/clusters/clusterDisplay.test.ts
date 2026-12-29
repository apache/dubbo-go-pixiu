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
import type { ClusterHistory } from '../../services/cluster-lifecycle-api'
import {
  buildClusterCommitMessage,
  clusterHistoryChanges,
  describeClusterDiffPath,
  formatClusterDiffValue,
  formatClusterRuntimeField,
} from './clusterDisplay'

function makeHistory(revision: number, port: number, address = '127.0.0.1'): ClusterHistory {
  return {
    revision,
    publishedAt: '2026-12-10T10:00:00Z',
    runtimeId: 1,
    object: {
      kind: 'AdminCluster',
      metadata: { name: 'order-backend' },
      spec: {
        type: 'Static',
        endpoint: { address, port },
      },
    },
  }
}

describe('clusterDisplay helpers', () => {
  it('maps cluster diff paths to localized labels', () => {
    expect(describeClusterDiffPath('spec.endpoint.port', false)).toBe('端点端口')
    expect(describeClusterDiffPath('spec.endpoint.port', true)).toBe('Endpoint port')
    expect(describeClusterDiffPath('spec.customField', false)).toBe('spec.customField')
  })

  it('computes field changes and commit messages across history revisions', () => {
    const rev1 = makeHistory(1, 20880)
    const rev2 = makeHistory(2, 20881)
    const rev3 = makeHistory(3, 20881, '10.0.0.8')

    expect(buildClusterCommitMessage(rev1, undefined, [], false)).toBe(
      '首次发布 Static · 127.0.0.1:20880',
    )

    const diff12 = clusterHistoryChanges(rev2, rev1, false)
    expect(diff12).toEqual([{ field: '端点端口', before: '20880', after: '20881' }])
    expect(buildClusterCommitMessage(rev2, rev1, diff12, false)).toBe(
      '修改 端点端口（20880 → 20881）',
    )

    const diff23 = clusterHistoryChanges(rev3, rev2, true)
    expect(buildClusterCommitMessage(rev3, rev2, diff23, true)).toBe(
      'Update Endpoint address (127.0.0.1 → 10.0.0.8)',
    )
  })

  it('safely formats unknown runtime and diff values without [object Object]', () => {
    expect(formatClusterDiffValue(null)).toBe('∅')
    expect(formatClusterDiffValue({ host: '127.0.0.1' })).toBe('{"host":"127.0.0.1"}')
    expect(formatClusterRuntimeField({ nested: true }, '—')).toBe('—')
    expect(formatClusterRuntimeField(20880, '—')).toBe('20880')
    expect(formatClusterRuntimeField(0, '—')).toBe('—')
  })
})
