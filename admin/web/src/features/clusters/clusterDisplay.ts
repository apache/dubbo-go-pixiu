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

import type { AdminClusterObject, ClusterHistory } from '../../services/cluster-lifecycle-api'

export type ClusterHistoryChange = {
  readonly field: string
  readonly before: string
  readonly after: string
}

const CLUSTER_DIFF_LABELS: Record<string, readonly [zh: string, en: string]> = {
  'metadata.name': ['集群名称', 'Cluster name'],
  'spec.type': ['发现类型', 'Discovery type'],
  'spec.endpoint.address': ['端点地址', 'Endpoint address'],
  'spec.endpoint.port': ['端点端口', 'Endpoint port'],
  'spec.endpoint': ['后端端点', 'Backend endpoint'],
}

export function describeClusterDiffPath(path: string, isEnglish: boolean): string {
  const mapped = CLUSTER_DIFF_LABELS[path]
  if (mapped) return isEnglish ? mapped[1] : mapped[0]
  return path
}

export function formatClusterDiffValue(value: unknown): string {
  if (value === null || value === undefined || value === '') return '∅'
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  try {
    return JSON.stringify(value)
  } catch {
    return '∅'
  }
}

export function formatClusterRuntimeField(value: unknown, fallback: string): string {
  if (typeof value === 'string') return value || fallback
  if (typeof value === 'number') return value ? String(value) : fallback
  if (typeof value === 'boolean') return String(value)
  return fallback
}

export function clusterEndpointSummary(object: AdminClusterObject): string {
  const address = object.spec?.endpoint?.address?.trim() || '—'
  const port = object.spec?.endpoint?.port
  const portText = port === undefined || port === null || port === '' ? '—' : String(port)
  return `${address}:${portText}`
}

function readComparableFields(object: AdminClusterObject): Record<string, string> {
  return {
    'metadata.name': object.metadata.name || '',
    'spec.type': object.spec?.type || '',
    'spec.endpoint.address': object.spec?.endpoint?.address || '',
    'spec.endpoint.port':
      object.spec?.endpoint?.port === undefined || object.spec?.endpoint?.port === null
        ? ''
        : String(object.spec.endpoint.port),
  }
}

export function clusterHistoryChanges(
  entry: ClusterHistory,
  previous: ClusterHistory | undefined,
  isEnglish: boolean,
): ClusterHistoryChange[] {
  if (!previous) return []
  const prevFields = readComparableFields(previous.object)
  const currFields = readComparableFields(entry.object)
  const changes: ClusterHistoryChange[] = []
  for (const key of Object.keys(currFields)) {
    if (prevFields[key] !== currFields[key]) {
      changes.push({
        field: describeClusterDiffPath(key, isEnglish),
        before: prevFields[key] || '∅',
        after: currFields[key] || '∅',
      })
    }
  }
  return changes
}

export function buildClusterCommitMessage(
  entry: ClusterHistory,
  previous: ClusterHistory | undefined,
  changes: ClusterHistoryChange[],
  isEnglish: boolean,
): string {
  const type = entry.object.spec?.type || 'Cluster'
  const endpoint = clusterEndpointSummary(entry.object)

  if (!previous) {
    return isEnglish ? `Initial publish ${type} · ${endpoint}` : `首次发布 ${type} · ${endpoint}`
  }
  if (changes.length === 0) {
    return isEnglish
      ? `Republish identical config (same as rev ${previous.revision})`
      : `重新发布（配置与 rev ${previous.revision} 一致）`
  }
  if (changes.length === 1) {
    const [single] = changes
    return isEnglish
      ? `Update ${single.field} (${single.before} → ${single.after})`
      : `修改 ${single.field}（${single.before} → ${single.after}）`
  }
  const fields = changes
    .slice(0, 3)
    .map((item) => item.field)
    .join(isEnglish ? ', ' : '、')
  let suffix = ''
  if (changes.length > 3) {
    suffix = isEnglish ? ` +${changes.length - 3}` : ` 等 ${changes.length} 项`
  }
  return isEnglish ? `Update ${fields}${suffix}` : `修改 ${fields}${suffix}`
}
