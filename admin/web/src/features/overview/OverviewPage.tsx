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

import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  Activity,
  ArrowRight,
  BarChart3,
  Boxes,
  CheckCircle2,
  GitBranch,
  Network,
  RefreshCw,
} from 'lucide-react'
import { PageHeader } from '../../components/ui'
import { pickText, type Locale } from '../../i18n'
import { clusterApi } from '../../services/cluster-api'
import { clusterLifecycleApi, type ClusterDraft } from '../../services/cluster-lifecycle-api'
import { listenerApi } from '../../services/listener-api'
import { routeBindingApi } from '../../services/route-binding-api'
import { asJsonObject, type JsonObject, type RouteBinding } from '../../types/api'
import { classifyRouteLifecycle, type RouteLifecycleBadge } from '../config/routeDisplay'

export type OverviewTargetSection =
  'API routes' | 'Clusters' | 'Listeners' | 'Settings' | 'OPA policies'

type OverviewRouteItem = {
  readonly name: string
  readonly method: string
  readonly path: string
  readonly targetPrimary: string
  readonly lifecycle: RouteLifecycleBadge
}

type AttentionItem = {
  readonly id: string
  readonly tone: 'warning' | 'neutral'
  readonly title: string
  readonly detail: string
  readonly actionLabel: string
  readonly onAction: () => void
}

type OverviewSnapshot = {
  readonly routes: OverviewRouteItem[]
  readonly clusters: JsonObject[]
  readonly clusterDrafts: ClusterDraft[]
  readonly listeners: JsonObject[]
}

function buildOverviewRouteItem(
  binding: RouteBinding,
  publishedMap: Map<string, RouteBinding>,
  locale: Locale,
): OverviewRouteItem {
  const name = binding.object.metadata.name || `route.${binding.resourceId}`
  const spec = binding.object.spec
  const published = publishedMap.get(name)
  const publishedEnabled = published ? published.object.spec.enabled !== false : null
  const publishStatus = binding.publishStatus ?? {
    draftRevision: binding.revision,
    publishedRevision: published?.revision ?? 0,
    publishedExists: Boolean(published),
    dirty: !published,
  }
  const lifecycle = classifyRouteLifecycle(publishStatus, publishedEnabled, locale)
  const app = spec.serviceSelection.application?.trim() || ''
  const invokeMethod = spec.invocation.method?.trim() || ''
  const targetPrimary = [app, invokeMethod].filter(Boolean).join(' · ')
  return {
    name,
    method: (spec.entry.method || 'GET').toUpperCase(),
    path: spec.entry.path || '—',
    targetPrimary: targetPrimary || pickText(locale, 'Dubbo 服务', 'Dubbo service'),
    lifecycle,
  }
}

function summarizeClusterDrafts(clusters: JsonObject[], drafts: ClusterDraft[]) {
  const publishedIDs = new Set(
    clusters.map((item) => Number(item.id)).filter((id) => Number.isInteger(id) && id > 0),
  )
  let draftOnlyCount = 0
  let missingPublishedCount = 0
  for (const draft of drafts) {
    if (!draft.sourceId) draftOnlyCount += 1
    else if (!publishedIDs.has(draft.sourceId)) missingPublishedCount += 1
  }
  return {
    totalUnique: clusters.length + draftOnlyCount + missingPublishedCount,
    publishedCount: clusters.length,
    draftOnlyCount,
    missingPublishedCount,
    pendingCount: draftOnlyCount + missingPublishedCount,
  }
}

function listenerPortSummary(listeners: JsonObject[], locale: Locale): string {
  const ports = listeners
    .map((item) => {
      const address = asJsonObject(item.address)
      const socket = asJsonObject(address['socket-address'] ?? address.socket_address)
      const port = socket.port
      if (typeof port === 'number' || typeof port === 'string') {
        return port ? `:${port}` : ''
      }
      return ''
    })
    .filter(Boolean)
  if (ports.length === 0) return pickText(locale, '实时配置数量', 'Live config count')
  const preview = ports.slice(0, 3).join(' · ')
  return ports.length > 3 ? `${preview} +${ports.length - 3}` : preview
}

function countConfiguredClusters(clusters: JsonObject[]): number {
  return clusters.filter((item) => Boolean(item.address && item.port)).length
}

function countConfiguredListeners(listeners: JsonObject[]): number {
  return listeners.filter((item) => {
    const address = asJsonObject(item.address)
    const socket = asJsonObject(address['socket-address'] ?? address.socket_address)
    return Boolean(socket.address && socket.port)
  }).length
}

function buildAttentionItems(
  snapshot: OverviewSnapshot,
  locale: Locale,
  onNavigate: (section: OverviewTargetSection) => void,
  onOpenRoute: (routeName: string) => void,
): AttentionItem[] {
  const list: AttentionItem[] = []
  for (const route of snapshot.routes.filter((item) => item.lifecycle.pendingPublish).slice(0, 4)) {
    list.push({
      id: `pending-${route.name}`,
      tone: 'warning',
      title: pickText(
        locale,
        `路由「${route.name}」有未发布改动`,
        `Route “${route.name}” has unpublished changes`,
      ),
      detail: `${route.method} ${route.path} → ${route.targetPrimary}`,
      actionLabel: pickText(locale, '去发布', 'Review'),
      onAction: () => onOpenRoute(route.name),
    })
  }
  const clusterSummary = summarizeClusterDrafts(snapshot.clusters, snapshot.clusterDrafts)
  if (clusterSummary.pendingCount > 0) {
    list.push({
      id: 'pending-cluster-drafts',
      tone: 'warning',
      title: pickText(
        locale,
        `${clusterSummary.pendingCount} 个集群草稿尚未发布到运行时`,
        `${clusterSummary.pendingCount} cluster draft(s) are not published`,
      ),
      detail:
        clusterSummary.missingPublishedCount > 0
          ? pickText(
              locale,
              `其中 ${clusterSummary.missingPublishedCount} 个关联的原集群已删除，请恢复或另存草稿`,
              `${clusterSummary.missingPublishedCount} reference a deleted runtime cluster`,
            )
          : pickText(
              locale,
              '前往集群页面完成校验并原子发布',
              'Open Clusters to validate and publish',
            ),
      actionLabel: pickText(locale, '管理集群', 'Review'),
      onAction: () => onNavigate('Clusters'),
    })
  }
  const disabledRoutes = snapshot.routes.filter((item) => item.lifecycle.tone === 'disabled')
  if (disabledRoutes.length > 0) {
    list.push({
      id: 'disabled-routes',
      tone: 'neutral',
      title: pickText(
        locale,
        `${disabledRoutes.length} 条已发布路由处于停用状态`,
        `${disabledRoutes.length} published route(s) are disabled`,
      ),
      detail: disabledRoutes
        .slice(0, 3)
        .map((item) => item.name)
        .join(' · '),
      actionLabel: pickText(locale, '查看路由', 'View routes'),
      onAction: () => onNavigate('API routes'),
    })
  }
  const incompleteClusters = snapshot.clusters.length - countConfiguredClusters(snapshot.clusters)
  if (incompleteClusters > 0) {
    list.push({
      id: 'incomplete-clusters',
      tone: 'warning',
      title: pickText(
        locale,
        `${incompleteClusters} 个集群尚未配置端点地址`,
        `${incompleteClusters} cluster(s) missing endpoint address`,
      ),
      detail: pickText(locale, '请补全 address 与 port 字段', 'Configure address and port'),
      actionLabel: pickText(locale, '去检查', 'Inspect'),
      onAction: () => onNavigate('Clusters'),
    })
  }
  const incompleteListeners =
    snapshot.listeners.length - countConfiguredListeners(snapshot.listeners)
  if (incompleteListeners > 0) {
    list.push({
      id: 'incomplete-listeners',
      tone: 'warning',
      title: pickText(
        locale,
        `${incompleteListeners} 个监听器尚未配置监听地址`,
        `${incompleteListeners} listener(s) missing socket address`,
      ),
      detail: pickText(locale, '请检查 socket-address 配置', 'Check socket-address settings'),
      actionLabel: pickText(locale, '去检查', 'Inspect'),
      onAction: () => onNavigate('Listeners'),
    })
  }
  return list
}

function OverviewMetricCards({
  locale,
  routes,
  clusters,
  clusterDrafts,
  listeners,
  onNavigate,
}: Readonly<{
  locale: Locale
  routes: OverviewRouteItem[]
  clusters: JsonObject[]
  clusterDrafts: ClusterDraft[]
  listeners: JsonObject[]
  onNavigate: (section: OverviewTargetSection) => void
}>) {
  const publishedRoutes = routes.filter((item) => item.lifecycle.tone !== 'draft').length
  const clusterSummary = summarizeClusterDrafts(clusters, clusterDrafts)
  const portSummary = listenerPortSummary(listeners, locale)

  return (
    <div className="metric-grid">
      <button type="button" className="metric metric-link" onClick={() => onNavigate('API routes')}>
        <div className="metric-top">
          <span>{pickText(locale, 'API 路由', 'API routes')}</span>
          <GitBranch size={17} />
        </div>
        <strong>{routes.length}</strong>
        <small>
          {routes.length > 0
            ? pickText(
                locale,
                `已发布 ${publishedRoutes} · 仅草稿 ${routes.length - publishedRoutes}`,
                `${publishedRoutes} published · ${routes.length - publishedRoutes} draft`,
              )
            : pickText(locale, '实时配置数量', 'Live config count')}
        </small>
      </button>

      <button type="button" className="metric metric-link" onClick={() => onNavigate('Clusters')}>
        <div className="metric-top">
          <span>{pickText(locale, '集群', 'Clusters')}</span>
          <Boxes size={17} />
        </div>
        <strong>{clusterSummary.totalUnique}</strong>
        <small>
          {clusterSummary.totalUnique > 0
            ? pickText(
                locale,
                `已发布 ${clusterSummary.publishedCount} · 仅草稿 ${clusterSummary.pendingCount}`,
                `${clusterSummary.publishedCount} published · ${clusterSummary.pendingCount} draft`,
              )
            : pickText(locale, '实时配置数量', 'Live config count')}
        </small>
      </button>

      <button type="button" className="metric metric-link" onClick={() => onNavigate('Listeners')}>
        <div className="metric-top">
          <span>{pickText(locale, '监听器', 'Listeners')}</span>
          <Network size={17} />
        </div>
        <strong>{listeners.length}</strong>
        <small>{portSummary}</small>
      </button>

      <div className="metric">
        <div className="metric-top">
          <span>{pickText(locale, 'P95 延迟', 'P95 latency')}</span>
          <Activity size={17} />
        </div>
        <strong>—</strong>
        <small>{pickText(locale, '后端暂未提供指标接口', 'No metrics endpoint yet')}</small>
      </div>
    </div>
  )
}

function ObservabilityPlaceholders({ locale }: Readonly<{ locale: Locale }>) {
  return (
    <div className="grid-main">
      <section className="panel traffic">
        <div className="panel-head">
          <div>
            <h2>{pickText(locale, '流量趋势', 'Traffic volume')}</h2>
            <span>
              {pickText(
                locale,
                '当前后端未提供流量指标接口',
                'The backend does not expose traffic metrics yet',
              )}
            </span>
          </div>
          <span className="badge paused">
            <i />
            {pickText(locale, '待接入', 'Not available')}
          </span>
        </div>
        <div className="unavailable">
          <Activity size={26} />
          <b>{pickText(locale, '暂无流量指标', 'No traffic metrics')}</b>
          <span>
            {pickText(
              locale,
              '配置管理接口已接通；指标接口加入后这里会自动接入。',
              'Configuration APIs are connected. This panel is ready for a metrics endpoint.',
            )}
          </span>
        </div>
      </section>

      <section className="panel rank">
        <div className="panel-head">
          <div>
            <h2>{pickText(locale, '请求排行', 'Request ranking')}</h2>
            <span>{pickText(locale, '按后台请求次数排序', 'Ranked by backend request count')}</span>
          </div>
          <BarChart3 size={17} />
        </div>
        <div className="unavailable request-rank-empty">
          <BarChart3 size={26} />
          <b>{pickText(locale, '待接入', 'Pending integration')}</b>
          <span>
            {pickText(
              locale,
              '后续这里会列出后台请求次数排名。',
              'Backend request counts will be ranked here once metrics are connected.',
            )}
          </span>
        </div>
      </section>
    </div>
  )
}

function PendingItemsBody({
  locale,
  loading,
  items,
}: Readonly<{
  locale: Locale
  loading: boolean
  items: AttentionItem[]
}>) {
  if (loading) {
    return <div className="loading-skeleton" style={{ margin: 0 }} />
  }
  if (items.length === 0) {
    return (
      <div className="overview-ready">
        <CheckCircle2 size={24} />
        <b>{pickText(locale, '当前配置状态良好', 'Everything looks ready')}</b>
        <span>
          {pickText(
            locale,
            '已配置的路由、集群与监听器均处于同步可用状态。',
            'Configured routes, clusters, and listeners are synced and ready.',
          )}
        </span>
      </div>
    )
  }
  return (
    <div className="attention-list">
      {items.map((item) => (
        <div className="attention-row" key={item.id}>
          <i className={`attention-dot ${item.tone}`} />
          <div className="attention-copy">
            <strong>{item.title}</strong>
            <small>{item.detail}</small>
          </div>
          <button type="button" className="link-btn" onClick={item.onAction}>
            {item.actionLabel}
            <ArrowRight size={14} />
          </button>
        </div>
      ))}
    </div>
  )
}

function PendingItemsPanel({
  locale,
  loading,
  items,
}: Readonly<{
  locale: Locale
  loading: boolean
  items: AttentionItem[]
}>) {
  return (
    <section className="panel recent">
      <div className="panel-head">
        <div>
          <h2>{pickText(locale, '待处理项', 'Pending review')}</h2>
          <span>
            {pickText(
              locale,
              '基于当前路由、集群与监听器真实配置汇总待发布与待完善项',
              'Live checks across pending drafts, endpoints, and listeners',
            )}
          </span>
        </div>
        <span className={`badge ${items.length === 0 ? 'enabled' : 'draft'}`}>
          <i />
          {items.length === 0
            ? pickText(locale, '全部就绪', 'All ready')
            : pickText(locale, `${items.length} 项待处理`, `${items.length} to review`)}
        </span>
      </div>
      <PendingItemsBody locale={locale} loading={loading} items={items} />
    </section>
  )
}

export function OverviewPage({
  locale,
  onNavigate,
  onOpenRoute,
  onCountsSync,
}: Readonly<{
  locale: Locale
  onNavigate: (section: OverviewTargetSection) => void
  onOpenRoute: (routeName: string) => void
  onCountsSync?: (counts: { resources: number; clusters: number; listeners: number }) => void
}>) {
  const [snapshot, setSnapshot] = useState<OverviewSnapshot>({
    routes: [],
    clusters: [],
    clusterDrafts: [],
    listeners: [],
  })
  const [loading, setLoading] = useState(true)

  const load = useCallback(async () => {
    setLoading(true)
    const [draftRes, publishedRes, clusterRes, clusterDraftRes, listenerRes] =
      await Promise.allSettled([
        routeBindingApi.list('draft'),
        routeBindingApi.list('published'),
        clusterApi.list(),
        clusterLifecycleApi.listDrafts(),
        listenerApi.list(),
      ])
    const draftBindings = draftRes.status === 'fulfilled' ? draftRes.value : []
    const publishedBindings = publishedRes.status === 'fulfilled' ? publishedRes.value : []
    const clusters = clusterRes.status === 'fulfilled' ? clusterRes.value : []
    const clusterDrafts = clusterDraftRes.status === 'fulfilled' ? clusterDraftRes.value : []
    const listeners = listenerRes.status === 'fulfilled' ? listenerRes.value : []
    const publishedMap = new Map(
      publishedBindings.map((binding) => [binding.object.metadata.name, binding]),
    )
    const routes = draftBindings.map((binding) =>
      buildOverviewRouteItem(binding, publishedMap, locale),
    )
    setSnapshot({ routes, clusters, clusterDrafts, listeners })
    onCountsSync?.({
      resources: routes.length,
      clusters: clusters.length,
      listeners: listeners.length,
    })
    setLoading(false)
  }, [locale, onCountsSync])

  useEffect(() => {
    void load()
  }, [load])

  const attentionItems = useMemo(
    () => buildAttentionItems(snapshot, locale, onNavigate, onOpenRoute),
    [locale, onNavigate, onOpenRoute, snapshot],
  )

  return (
    <>
      <PageHeader
        title={pickText(locale, '网关运行概览', 'Gateway overview')}
        description={pickText(
          locale,
          '汇总当前 Pixiu Admin 后端的实时配置规模与运行状态。',
          'Live configuration counts from the connected Pixiu Admin backend.',
        )}
        actions={
          <>
            <button type="button" className="secondary" onClick={() => void load()}>
              <RefreshCw size={14} />
              {pickText(locale, '刷新', 'Refresh')}
            </button>
            <button type="button" className="primary" onClick={() => onNavigate('API routes')}>
              <GitBranch size={15} />
              {pickText(locale, 'API 路由', 'API routes')}
            </button>
          </>
        }
      />

      <OverviewMetricCards
        locale={locale}
        routes={snapshot.routes}
        clusters={snapshot.clusters}
        clusterDrafts={snapshot.clusterDrafts}
        listeners={snapshot.listeners}
        onNavigate={onNavigate}
      />

      <ObservabilityPlaceholders locale={locale} />

      <PendingItemsPanel locale={locale} loading={loading} items={attentionItems} />
    </>
  )
}
