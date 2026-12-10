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

import { pickText, type Locale } from '../../i18n'
import type { RouteBindingDiffChange, RouteBindingPublishStatus } from '../../types/api'

export type RouteFilterBucket = 'Active' | 'Pending' | 'Disabled'

export type RouteLifecycleBadge = {
  readonly tone: 'enabled' | 'disabled' | 'draft'
  readonly primary: string
  readonly dirtyTag: string | null
  readonly pendingPublish: boolean
  readonly filterBucket: RouteFilterBucket
}

export function classifyRouteLifecycle(
  publishStatus: RouteBindingPublishStatus,
  publishedEnabled: boolean | null,
  locale: Locale,
): RouteLifecycleBadge {
  if (!publishStatus.publishedExists || publishedEnabled === null) {
    return {
      tone: 'draft',
      primary: pickText(locale, '仅草稿', 'Draft only'),
      dirtyTag: null,
      pendingPublish: true,
      filterBucket: 'Pending',
    }
  }

  const dirtyTag = publishStatus.dirty ? pickText(locale, '待发布更新', 'Unpublished edits') : null

  if (!publishedEnabled) {
    return {
      tone: 'disabled',
      primary: pickText(locale, '已停用', 'Disabled'),
      dirtyTag,
      pendingPublish: Boolean(publishStatus.dirty),
      filterBucket: publishStatus.dirty ? 'Pending' : 'Disabled',
    }
  }

  return {
    tone: 'enabled',
    primary: pickText(locale, '运行中', 'Active'),
    dirtyTag,
    pendingPublish: Boolean(publishStatus.dirty),
    filterBucket: publishStatus.dirty ? 'Pending' : 'Active',
  }
}

export type PathSegment = {
  readonly text: string
  readonly isParam: boolean
}

export function splitPathSegments(path: string): PathSegment[] {
  if (!path || path === '-') return [{ text: path || '—', isParam: false }]
  return path.split(/(:[A-Za-z0-9_]+|\{[A-Za-z0-9_]+\})/).reduce<PathSegment[]>((acc, part) => {
    if (!part) return acc
    const isParam =
      (part.startsWith(':') && part.length > 1) || (part.startsWith('{') && part.endsWith('}'))
    acc.push({ text: part, isParam })
    return acc
  }, [])
}

const diffFieldLabels: Record<string, readonly [string, string]> = {
  'metadata.name': ['路由名称', 'Route name'],
  'spec.entry.protocol': ['入口协议', 'Entry protocol'],
  'spec.entry.method': ['请求方法', 'HTTP method'],
  'spec.entry.path': ['入口路径', 'Route path'],
  'spec.backendRef.type': ['后端发现方式', 'Backend discovery'],
  'spec.backendRef.clusterName': ['后端集群', 'Backend cluster'],
  'spec.serviceSelection.application': ['应用名', 'Application'],
  'spec.serviceSelection.interface': ['Dubbo 接口', 'Service interface'],
  'spec.serviceSelection.group': ['分组', 'Group'],
  'spec.serviceSelection.version': ['版本', 'Version'],
  'spec.invocation.method': ['Dubbo 方法', 'Dubbo method'],
  'spec.invocation.timeout': ['超时时间', 'Timeout'],
  'spec.invocation.parameters': ['参数映射', 'Parameter mappings'],
  'spec.enabled': ['启停状态', 'Route status'],
}

export function describeRouteDiffPath(path: string, isEnglish: boolean): string {
  const exact = diffFieldLabels[path]
  if (exact) return isEnglish ? exact[1] : exact[0]

  const paramMatch = /^spec\.invocation\.parameters\[(\d+)\](?:\.(.+))?$/.exec(path)
  if (paramMatch) {
    const idx = Number(paramMatch[1]) + 1
    const field = paramMatch[2]
    if (field === 'from') return isEnglish ? `Param #${idx} · Source` : `参数 #${idx} · HTTP 来源`
    if (field === 'to') return isEnglish ? `Param #${idx} · Index` : `参数 #${idx} · 参数位置`
    if (field === 'type') return isEnglish ? `Param #${idx} · Type` : `参数 #${idx} · Dubbo 类型`
    return isEnglish ? `Param #${idx}` : `参数映射 #${idx}`
  }

  return path
}

export type DiffChangeKind = 'added' | 'removed' | 'modified'

function isEmptyDiffValue(value: unknown): boolean {
  return value === null || value === undefined || value === ''
}

export function classifyDiffChange(change: RouteBindingDiffChange): DiffChangeKind {
  const beforeEmpty = isEmptyDiffValue(change.before)
  const afterEmpty = isEmptyDiffValue(change.after)
  if (beforeEmpty && !afterEmpty) return 'added'
  if (!beforeEmpty && afterEmpty) return 'removed'
  return 'modified'
}

export type ParamSourceKind = 'uri' | 'queryStrings' | 'headers' | 'requestBody' | 'custom'

const PARAM_PREFIXES: Array<{
  readonly kind: Exclude<ParamSourceKind, 'custom'>
  readonly prefix: string
}> = [
  { kind: 'uri', prefix: 'uri.' },
  { kind: 'queryStrings', prefix: 'queryStrings.' },
  { kind: 'headers', prefix: 'headers.' },
  { kind: 'requestBody', prefix: 'requestBody.' },
]

export function parseParamSource(from: string): {
  readonly kind: ParamSourceKind
  readonly key: string
} {
  if (!from) return { kind: 'queryStrings', key: '' }
  for (const item of PARAM_PREFIXES) {
    if (from.startsWith(item.prefix)) {
      return { kind: item.kind, key: from.slice(item.prefix.length) }
    }
  }
  return { kind: 'custom', key: from }
}

export function formatParamSource(kind: ParamSourceKind, key: string): string {
  const trimmed = key.trim()
  if (kind === 'custom') return key
  const entry = PARAM_PREFIXES.find((item) => item.kind === kind)
  if (!entry) return key
  return trimmed ? `${entry.prefix}${trimmed}` : ''
}
