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

import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  AlertCircle,
  ArrowRight,
  Boxes,
  Code2,
  FileCode2,
  GitBranch,
  Info,
  Network,
  Plus,
  Radio,
  RefreshCw,
  Save,
  Search,
  Server,
  SlidersHorizontal,
  Trash2,
  X,
} from 'lucide-react'
import { ConfirmDialog, PageHeader, useToast } from '../../components/ui'
import { clusterApi } from '../../services/cluster-api'
import { ClusterLifecyclePage } from '../clusters/ClusterLifecyclePage'
import { listenerApi } from '../../services/listener-api'
import { pluginGroupApi } from '../../services/plugin-group-api'
import { rateLimitApi } from '../../services/rate-limit-api'
import { opaApi } from '../../services/opa-api'
import { baseApi } from '../../services/base-api'
import { Locale, pickText, translateText } from '../../i18n'
import { RouteBindingEditor } from './RouteBindingEditor'
import { RouteBindingHistoryList } from './RouteBindingHistory'
import {
  classifyRouteLifecycle,
  splitPathSegments,
  type RouteFilterBucket,
  type RouteLifecycleBadge,
} from './routeDisplay'
import { routeBindingApi } from '../../services/route-binding-api'
import { asJsonObject, JsonObject } from '../../types/api'
import type {
  RouteBinding,
  RouteBindingHistoryEntry,
  RouteBindingHistorySummary,
  RouteBindingPublishStatus,
} from '../../types/api'

type Kind = 'cluster' | 'listener' | 'plugin'
type RouteHistoryDialogState = {
  name: string
  entries: RouteBindingHistoryEntry[]
  loading: boolean
  rollingBack: string | null
  error: string
}

const templates: Record<Kind, string> = {
  cluster: 'name: local-cluster\ntype: Static\naddress: 127.0.0.1\nport: 20880\n',
  listener:
    'name: http-listener\naddress:\n  socket-address:\n    address: 0.0.0.0\n    port: 8888\nroute_config:\n  routes: []\n',
  plugin:
    'groupName: group1\nplugins:\n  - name: rate limit\n    version: 0.0.1\n    priority: 1000\n    externalLookupName: ExternalPluginRateLimit\n',
}

function routeHistoryRecoveryStatusLabel(deleted: boolean, locale: Locale) {
  if (deleted) return pickText(locale, '已删除', 'Deleted')
  return pickText(locale, '未启用', 'Not active')
}

function RouteBindingHistoryDialogBody({
  isEnglish,
  loading,
  error,
  entries,
  busyRevision,
  onAction,
}: {
  readonly isEnglish: boolean
  readonly loading: boolean
  readonly error?: string
  readonly entries: RouteBindingHistoryEntry[]
  readonly busyRevision: string | null
  readonly onAction: (revision: string) => void
}) {
  if (loading) {
    return (
      <div className="route-editor-loading">
        <div className="loading-skeleton" style={{ margin: 0 }} />
      </div>
    )
  }

  return (
    <>
      {error && (
        <div className="alert-banner error" role="alert" style={{ margin: '16px 22px 0' }}>
          <AlertCircle size={16} />
          <span>{error}</span>
        </div>
      )}
      {entries.length === 0 ? (
        <div className="route-diff-empty">
          <b>{isEnglish ? 'No history entries' : '没有历史版本'}</b>
        </div>
      ) : (
        <RouteBindingHistoryList
          isEnglish={isEnglish}
          entries={entries}
          canRollback
          action="restore"
          busyRevision={busyRevision}
          onAction={onAction}
        />
      )}
    </>
  )
}

function Editor({
  title,
  value,
  error,
  loading,
  onChange,
  onClose,
  onSave,
  saving,
  locale,
}: {
  readonly title: string
  readonly value: string
  readonly error?: string
  readonly loading?: boolean
  readonly onChange: (v: string) => void
  readonly onClose: () => void
  readonly onSave: () => void
  readonly saving: boolean
  readonly locale: Locale
}) {
  const tx = (text: string) => translateText(locale, text)

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !saving) onClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [saving, onClose])

  return (
    <dialog open className="drawer-backdrop" aria-modal="true" aria-label={title}>
      <button
        type="button"
        className="drawer-backdrop-dismiss"
        aria-label={tx('取消')}
        disabled={saving}
        onClick={onClose}
      />
      <div className="drawer">
        <div className="drawer-head">
          <div>
            <h2>{title}</h2>
          </div>
          <button
            type="button"
            className="icon-btn"
            aria-label={tx('取消')}
            disabled={saving}
            onClick={onClose}
          >
            <X size={18} />
          </button>
        </div>
        <div className="drawer-body">
          {error && (
            <div className="alert-banner error" role="alert">
              <AlertCircle size={16} />
              <span>{error}</span>
            </div>
          )}
          <div className="code-top">
            <span>
              <FileCode2 size={15} /> config.yaml
            </span>
            <span>{tx('由 Pixiu Admin 校验')}</span>
          </div>
          {loading ? (
            <div className="loading-skeleton" style={{ margin: 0, height: 320 }} />
          ) : (
            <textarea
              className="yaml-editor"
              value={value}
              onChange={(e) => onChange(e.target.value)}
              spellCheck={false}
            />
          )}
        </div>
        <div className="drawer-foot">
          <button type="button" className="secondary" disabled={saving} onClick={onClose}>
            {tx('取消')}
          </button>
          <button type="button" className="primary" disabled={saving || loading} onClick={onSave}>
            <Save size={15} />
            {saving ? tx('保存中…') : tx('保存')}
          </button>
        </div>
      </div>
    </dialog>
  )
}

function isEndpointUnavailable(message: string): boolean {
  const lower = message.toLowerCase()
  return lower.includes('404') || lower.includes('not found') || lower.includes('http_404')
}

function ErrorState({
  message,
  retry,
  locale,
}: {
  readonly message: string
  readonly retry: () => void
  readonly locale: Locale
}) {
  const unavailable = isEndpointUnavailable(message)
  return (
    <div className="empty" role="alert">
      {unavailable ? <Info size={26} /> : <AlertCircle size={26} />}
      <b>
        {unavailable
          ? pickText(locale, '当前后端暂未开放此接口', 'Endpoint not registered on backend')
          : pickText(locale, '加载失败', 'Unable to load data')}
      </b>
      <span>
        {unavailable
          ? pickText(
              locale,
              `后端返回未找到对应接口（${message}），待 Admin 后端注册该能力后即可使用。`,
              `The connected Pixiu Admin backend does not expose this endpoint yet (${message}).`,
            )
          : message}
      </span>
      <button type="button" className="secondary" onClick={retry}>
        {translateText(locale, '重试')}
      </button>
    </div>
  )
}

type ConfigFilter = 'All' | 'Connected' | 'Draft'
type ConfigRow = {
  item: JsonObject
  id: string
  title: string
  subtitle: string
  kindLabel: string
  detail: string
  pluginList: string[]
  status: ConfigFilter
}

function configIdentity(kind: Kind, item: JsonObject) {
  return kind === 'listener'
    ? String(item.name || '')
    : kind === 'plugin'
      ? String(item.name || item.groupName || '')
      : String(item.id ?? item.name ?? '')
}

function pluginNames(item: JsonObject) {
  const plugins = Array.isArray(item.plugins) ? item.plugins : []
  const names = plugins
    .map((plugin: unknown) => {
      const value = asJsonObject(plugin).name ?? asJsonObject(plugin).externalLookupName
      return typeof value === 'string' ? value : ''
    })
    .filter(Boolean)
  if (names.length) return names
  return [...String(item.content || '').matchAll(/^\s*-\s+name:\s*['"]?([^'"\n]+)['"]?\s*$/gm)]
    .map((match) => match[1].trim())
    .filter(Boolean)
}

function configRow(kind: Kind, item: JsonObject, index: number, locale: Locale): ConfigRow {
  const id = configIdentity(kind, item) || `item-${index}`
  if (kind === 'cluster') {
    const endpoint =
      item.address && item.port
        ? `${item.address}:${item.port}`
        : translateText(locale, '未配置端点')
    return {
      item,
      id,
      title: String(item.name || `cluster.${id}`),
      subtitle: `#${id}`,
      kindLabel: String(item.type || 'Static'),
      detail: endpoint,
      pluginList: [],
      status: item.address && item.port ? 'Connected' : 'Draft',
    }
  }
  if (kind === 'listener') {
    const address = asJsonObject(item.address)
    const socket = asJsonObject(address['socket-address'] ?? address.socket_address)
    const endpoint =
      socket.address && socket.port
        ? `${socket.address}:${socket.port}`
        : translateText(locale, '未配置监听地址')
    const routeConfig = asJsonObject(item.route_config)
    const routeCount = Array.isArray(routeConfig.routes) ? routeConfig.routes.length : 0
    return {
      item,
      id,
      title: String(item.name || `listener.${id}`),
      subtitle: endpoint,
      kindLabel: 'HTTP',
      detail: locale === 'en-US' ? `${routeCount} routes` : `${routeCount} 条路由`,
      pluginList: [],
      status: socket.address && socket.port ? 'Connected' : 'Draft',
    }
  }
  const names = pluginNames(item)
  const preview = names.slice(0, 2).join(' · ') || translateText(locale, '暂无插件')
  return {
    item,
    id,
    title: String(item.name || item.groupName || `group.${id}`),
    subtitle: locale === 'en-US' ? `${names.length} plugins` : `${names.length} 个插件`,
    kindLabel: pickText(locale, '插件组', 'Plugin group'),
    detail: names.length > 2 ? `${preview} +${names.length - 2}` : preview,
    pluginList: names,
    status: names.length || String(item.content || '').trim() ? 'Connected' : 'Draft',
  }
}

const configSpecs: Record<
  Kind,
  {
    readonly title: string
    readonly enNoun: string
    readonly desc: string
    readonly typeColumn: string
    readonly detailColumn: string
    readonly icon: typeof Boxes
    readonly detailIcon: typeof Server
  }
> = {
  cluster: {
    title: '集群',
    enNoun: 'cluster',
    desc: '管理 Dubbo 集群、注册中心和服务端点。',
    typeColumn: '类型',
    detailColumn: '服务端点',
    icon: Boxes,
    detailIcon: Server,
  },
  listener: {
    title: '监听器',
    enNoun: 'listener',
    desc: '管理监听地址、端口、协议和路由匹配。',
    typeColumn: '协议',
    detailColumn: '路由',
    icon: Network,
    detailIcon: Radio,
  },
  plugin: {
    title: '插件组',
    enNoun: 'plugin group',
    desc: '管理网关过滤器插件组及其执行顺序。',
    typeColumn: '插件',
    detailColumn: '执行配置',
    icon: Code2,
    detailIcon: SlidersHorizontal,
  },
}

const configApis: Record<
  Kind,
  {
    readonly list: () => Promise<JsonObject[]>
    readonly detail: (id: string) => Promise<unknown>
    readonly save: (content: string, mode: 'create' | 'edit') => Promise<unknown>
    readonly remove: (id: string) => Promise<unknown>
  }
> = {
  cluster: {
    list: () => clusterApi.list(),
    detail: (id) => clusterApi.detail(id),
    save: (content, mode) => clusterApi.save(content, mode === 'create' ? 'PUT' : 'POST'),
    remove: (id) => clusterApi.remove(id),
  },
  listener: {
    list: () => listenerApi.list(),
    detail: (id) => listenerApi.detail(id),
    save: (content, mode) => listenerApi.save(content, mode === 'create' ? 'PUT' : 'POST'),
    remove: (id) => listenerApi.remove(id),
  },
  plugin: {
    list: () => pluginGroupApi.list(),
    detail: (id) => pluginGroupApi.detail(id),
    save: (content, mode) => pluginGroupApi.save(content, mode === 'create' ? 'POST' : 'PUT'),
    remove: (id) => pluginGroupApi.remove(id),
  },
}

function configStatusLabel(locale: Locale, value: ConfigFilter) {
  if (value === 'All') return translateText(locale, '全部')
  if (value === 'Connected') return translateText(locale, '已连接')
  return translateText(locale, '待配置')
}

function configActionTitle(kind: Kind, locale: Locale, mode: 'create' | 'edit') {
  const spec = configSpecs[kind]
  if (locale === 'en-US') {
    const verb = mode === 'create' ? 'Create' : 'Edit'
    return `${verb} ${spec.enNoun}`
  }
  const verb = mode === 'create' ? '新建' : '编辑'
  return `${verb}${spec.title}`
}

function configDeleteTitle(kind: Kind, locale: Locale, id: string) {
  const spec = configSpecs[kind]
  if (locale === 'en-US') return `Delete ${spec.enNoun} “${id}”?`
  return `确认删除${spec.title}“${id}”？`
}

function ConfigListContent({
  kind,
  locale,
  loading,
  error,
  rows,
  filtered,
  onRetry,
  onCreate,
  onEdit,
  onRequestDelete,
}: {
  readonly kind: Kind
  readonly locale: Locale
  readonly loading: boolean
  readonly error: string
  readonly rows: ConfigRow[]
  readonly filtered: ConfigRow[]
  readonly onRetry: () => void
  readonly onCreate: () => void
  readonly onEdit: (item: JsonObject) => void
  readonly onRequestDelete: (id: string) => void
}) {
  const tx = (value: string) => translateText(locale, value)
  const spec = configSpecs[kind]
  const title = tx(spec.title)
  const Icon = spec.icon
  const DetailIcon = spec.detailIcon

  if (loading) return <div className="loading-skeleton" />
  if (error) return <ErrorState message={error} retry={onRetry} locale={locale} />
  if (rows.length === 0) {
    return (
      <div className="empty">
        <Icon size={27} />
        <b>
          {tx('暂无')}
          {title}
        </b>
        <span>{tx('点击右上角新建配置。')}</span>
        <button type="button" className="primary" onClick={onCreate}>
          {configActionTitle(kind, locale, 'create')}
        </button>
      </div>
    )
  }

  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>{title}</th>
            <th>{tx(spec.typeColumn)}</th>
            <th>{tx(spec.detailColumn)}</th>
            <th>{tx('状态')}</th>
            <th aria-label={tx('操作')} />
          </tr>
        </thead>
        <tbody>
          {filtered.map((row) => (
            <tr key={row.id}>
              <td>
                <b>{row.title}</b>
                <small>{row.subtitle}</small>
              </td>
              <td>
                <span className="mono">{row.kindLabel}</span>
              </td>
              <td>
                {kind === 'plugin' && row.pluginList.length > 0 ? (
                  <div className="plugin-chain" title={row.pluginList.join(' → ')}>
                    {row.pluginList.slice(0, 3).map((pluginName, idx) => (
                      <span className="plugin-chip-wrap" key={`${pluginName}-${idx}`}>
                        {idx > 0 && <ArrowRight size={12} aria-hidden="true" />}
                        <span className="plugin-chip">{pluginName}</span>
                      </span>
                    ))}
                    {row.pluginList.length > 3 && (
                      <span className="plugin-chip muted">+{row.pluginList.length - 3}</span>
                    )}
                  </div>
                ) : (
                  <span className="target" title={row.detail}>
                    <DetailIcon size={16} />
                    <span className="target-text">{row.detail}</span>
                  </span>
                )}
              </td>
              <td>
                <span className={`badge ${row.status.toLowerCase()}`}>
                  <i />
                  {configStatusLabel(locale, row.status)}
                </span>
              </td>
              <td>
                <div className="row-actions">
                  <button type="button" className="link-btn" onClick={() => onEdit(row.item)}>
                    {tx('编辑')}
                  </button>
                  <button
                    type="button"
                    className="link-btn danger-link"
                    onClick={() => {
                      const id = configIdentity(kind, row.item)
                      if (id) onRequestDelete(id)
                    }}
                  >
                    <Trash2 size={14} />
                    {tx('删除')}
                  </button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {filtered.length === 0 && (
        <div className="empty compact-empty">
          {pickText(locale, `没有匹配的${spec.title}`, `No matching ${title.toLowerCase()}`)}
        </div>
      )}
    </div>
  )
}

function ConfigListPage({ kind, locale }: { readonly kind: Kind; readonly locale: Locale }) {
  const toast = useToast()
  const spec = configSpecs[kind]
  const api = configApis[kind]
  const tx = (value: string) => translateText(locale, value)
  const title = tx(spec.title)
  const [items, setItems] = useState<JsonObject[]>([])
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState<ConfigFilter>('All')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [editor, setEditor] = useState<{
    mode: 'create' | 'edit'
    id: string
    value: string
    loading: boolean
    error: string
  } | null>(null)
  const [saving, setSaving] = useState(false)
  const [pendingDelete, setPendingDelete] = useState<{ id: string } | null>(null)
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const data = await configApis[kind].list()
      setItems(Array.isArray(data) ? data : [])
    } catch (e) {
      setError(e instanceof Error ? e.message : translateText(locale, '加载失败'))
    } finally {
      setLoading(false)
    }
  }, [kind, locale])

  useEffect(() => {
    void load()
  }, [load])

  const openCreate = () =>
    setEditor({ mode: 'create', id: '', value: templates[kind], loading: false, error: '' })

  const openEdit = async (item: JsonObject) => {
    const id = configIdentity(kind, item)
    setEditor({ mode: 'edit', id, value: '', loading: true, error: '' })
    try {
      const value = await api.detail(id)
      setEditor({
        mode: 'edit',
        id,
        value: typeof value === 'string' ? value : '',
        loading: false,
        error: '',
      })
    } catch (e) {
      setEditor(null)
      toast.error(e instanceof Error ? e.message : tx('加载详情失败'))
    }
  }

  const save = async () => {
    if (!editor) return
    setSaving(true)
    setEditor((current) => (current ? { ...current, error: '' } : current))
    try {
      await api.save(editor.value, editor.mode)
      setEditor(null)
      toast.success(tx('配置已保存。'))
      await load()
    } catch (e) {
      const msg = e instanceof Error ? e.message : tx('保存失败')
      setEditor((current) => (current ? { ...current, error: msg } : current))
    } finally {
      setSaving(false)
    }
  }

  const confirmRemove = async () => {
    if (!pendingDelete) return
    setDeleting(true)
    try {
      await api.remove(pendingDelete.id)
      setPendingDelete(null)
      toast.success(tx('配置已删除。'))
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : tx('删除失败'))
    } finally {
      setDeleting(false)
    }
  }

  const rows = useMemo(
    () => items.map((item, index) => configRow(kind, item, index, locale)),
    [items, kind, locale],
  )
  const counts = useMemo(
    () => ({
      All: rows.length,
      Connected: rows.filter((row) => row.status === 'Connected').length,
      Draft: rows.filter((row) => row.status === 'Draft').length,
    }),
    [rows],
  )
  const filtered = useMemo(
    () =>
      rows.filter(
        (row) =>
          (status === 'All' || row.status === status) &&
          `${row.title} ${row.subtitle} ${row.kindLabel} ${row.detail}`
            .toLowerCase()
            .includes(query.toLowerCase()),
      ),
    [query, rows, status],
  )
  const searchLabel = pickText(locale, `搜索${title}`, `Search ${title}`)
  const searchPlaceholder = pickText(
    locale,
    `搜索${title}、配置或地址`,
    `Search ${title}, config, or address`,
  )

  return (
    <div className="page-resource data-prototype">
      <PageHeader
        title={title}
        description={tx(spec.desc)}
        actions={
          <>
            <button type="button" className="secondary" onClick={() => void load()}>
              <RefreshCw size={14} />
              {tx('刷新')}
            </button>
            <button type="button" className="primary" onClick={openCreate}>
              <Plus size={15} />
              {configActionTitle(kind, locale, 'create')}
            </button>
          </>
        }
      />
      <div className="panel route-panel">
        <div className="toolbar">
          <label className="search">
            <Search size={16} />
            <input
              aria-label={searchLabel}
              placeholder={searchPlaceholder}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <div className="filters">
            {(['All', 'Connected', 'Draft'] as const).map((value) => (
              <button
                type="button"
                key={value}
                className={`filter ${status === value ? 'active' : ''}`}
                onClick={() => setStatus(value)}
              >
                {configStatusLabel(locale, value)} <span>{counts[value]}</span>
              </button>
            ))}
          </div>
        </div>
        <ConfigListContent
          kind={kind}
          locale={locale}
          loading={loading}
          error={error}
          rows={rows}
          filtered={filtered}
          onRetry={() => void load()}
          onCreate={openCreate}
          onEdit={(item) => void openEdit(item)}
          onRequestDelete={(id) => setPendingDelete({ id })}
        />
      </div>
      {editor && (
        <Editor
          locale={locale}
          title={configActionTitle(kind, locale, editor.mode)}
          value={editor.value}
          error={editor.error}
          loading={editor.loading}
          onChange={(value) => setEditor({ ...editor, value, error: '' })}
          onClose={() => setEditor(null)}
          onSave={() => void save()}
          saving={saving}
        />
      )}
      <ConfirmDialog
        open={Boolean(pendingDelete)}
        locale={locale}
        title={pendingDelete ? configDeleteTitle(kind, locale, pendingDelete.id) : ''}
        description={pickText(
          locale,
          '删除后该配置将从当前网关管理后台中移除，请确认未影响正在运行的路由。',
          'This configuration will be removed from Pixiu Admin. Make sure no active routes depend on it.',
        )}
        confirmLabel={
          deleting
            ? pickText(locale, '删除中…', 'Deleting…')
            : pickText(locale, '确认删除', 'Delete')
        }
        busy={deleting}
        onCancel={() => setPendingDelete(null)}
        onConfirm={() => void confirmRemove()}
      />
    </div>
  )
}

export function ClusterConfigPage({
  locale,
  onDirtyChange,
}: Readonly<{
  locale: Locale
  onDirtyChange?: (dirty: boolean) => void
}>) {
  return <ClusterLifecyclePage locale={locale} onDirtyChange={onDirtyChange} />
}
export function ListenerConfigPage({ locale }: { readonly locale: Locale }) {
  return <ConfigListPage kind="listener" locale={locale} />
}
export function PluginGroupConfigPage({ locale }: { readonly locale: Locale }) {
  return <ConfigListPage kind="plugin" locale={locale} />
}

type RouteFilter = 'All' | RouteFilterBucket
type RouteRow = {
  binding: RouteBinding
  id: string
  name: string
  path: string
  verb: string
  targetPrimary: string
  targetSecondary: string
  targetSearch: string
  lifecycle: RouteLifecycleBadge
  publishedRevision: number
  publishStatus: RouteBindingPublishStatus
}

function routeDisplayString(value: unknown, fallback: string) {
  return typeof value === 'string' && value.trim() ? value : fallback
}

function routeRow(
  binding: RouteBinding,
  published: Map<string, RouteBinding>,
  publishStatus: RouteBindingPublishStatus,
  locale: Locale,
): RouteRow {
  const object = binding.object
  const spec = asJsonObject(object.spec)
  const entry = asJsonObject(spec.entry)
  const service = asJsonObject(spec.serviceSelection)
  const invocation = asJsonObject(spec.invocation)
  const name = String(object.metadata?.name || `route.${binding.resourceId}`)
  const publishedBinding = published.get(name)
  const publishedSpec = publishedBinding ? asJsonObject(publishedBinding.object.spec) : null
  const publishedEnabled = publishedBinding ? publishedSpec?.enabled !== false : null
  const app = typeof service.application === 'string' ? service.application.trim() : ''
  const invokeMethod = typeof invocation.method === 'string' ? invocation.method.trim() : ''
  const iface = typeof service.interface === 'string' ? service.interface.trim() : ''
  const targetPrimary = [app, invokeMethod].filter(Boolean).join(' · ')

  return {
    binding,
    id: name,
    name,
    path: routeDisplayString(entry.path, '-'),
    verb: routeDisplayString(entry.method, 'GET').toUpperCase(),
    targetPrimary: targetPrimary || pickText(locale, 'Dubbo 服务', 'Dubbo service'),
    targetSecondary: iface,
    targetSearch: `${app} ${invokeMethod} ${iface}`,
    lifecycle: classifyRouteLifecycle(publishStatus, publishedEnabled, locale),
    publishedRevision: publishStatus.publishedRevision,
    publishStatus,
  }
}

function routeFilterLabel(locale: Locale, value: RouteFilter): string {
  switch (value) {
    case 'All':
      return translateText(locale, '全部')
    case 'Active':
      return pickText(locale, '运行中', 'Active')
    case 'Pending':
      return pickText(locale, '待发布', 'Pending')
    case 'Disabled':
      return pickText(locale, '已停用', 'Disabled')
  }
}

function RoutePathDisplay({ path }: { readonly path: string }) {
  return (
    <span className="route-path-code">
      {splitPathSegments(path).map((segment, index) =>
        segment.isParam ? (
          <mark className="route-path-param" key={`${segment.text}-${index}`}>
            {segment.text}
          </mark>
        ) : (
          <span key={`${segment.text}-${index}`}>{segment.text}</span>
        ),
      )}
    </span>
  )
}

function RouteTableSection({
  locale,
  loading,
  error,
  rows,
  filtered,
  deletingRoute,
  onRetry,
  onCreate,
  onEdit,
  onRequestDelete,
}: {
  readonly locale: Locale
  readonly loading: boolean
  readonly error: string
  readonly rows: RouteRow[]
  readonly filtered: RouteRow[]
  readonly deletingRoute: string | null
  readonly onRetry: () => void
  readonly onCreate: () => void
  readonly onEdit: (row: RouteRow) => void
  readonly onRequestDelete: (row: RouteRow) => void
}) {
  const tx = (value: string) => translateText(locale, value)

  if (loading) return <div className="loading-skeleton" />
  if (error) return <ErrorState message={error} retry={onRetry} locale={locale} />
  if (rows.length === 0) {
    return (
      <div className="empty">
        <GitBranch size={27} />
        <b>{pickText(locale, '暂无 API 路由', 'No API routes')}</b>
        <span>
          {pickText(
            locale,
            '真实资源列表为空，点击右上角创建第一条路由。',
            'No live resources yet. Use the button above to create the first route.',
          )}
        </span>
        <button type="button" className="primary" onClick={onCreate}>
          {pickText(locale, '新建 API 路由', 'Create API route')}
        </button>
      </div>
    )
  }

  return (
    <div className="table-wrap">
      <table className="route-table">
        <thead>
          <tr>
            <th>{pickText(locale, '入口与路由', 'Endpoint & route')}</th>
            <th>{tx('后端目标')}</th>
            <th>{tx('状态')}</th>
            <th aria-label={tx('操作')} />
          </tr>
        </thead>
        <tbody>
          {filtered.map((row, index) => (
            <tr key={`${row.id}-${row.verb}-${index}`}>
              <td>
                <button type="button" className="route-entry-cell-btn" onClick={() => onEdit(row)}>
                  <span className="route-entry-line">
                    <span className={`method ${row.verb.toLowerCase()}`}>{row.verb}</span>
                    <RoutePathDisplay path={row.path} />
                  </span>
                  <small className="route-sub-key">{row.name}</small>
                </button>
              </td>
              <td>
                <div
                  className="route-target-cell"
                  title={[row.targetPrimary, row.targetSecondary].filter(Boolean).join(' · ')}
                >
                  <span className="route-target-primary">
                    <Server size={15} />
                    <span>{row.targetPrimary}</span>
                  </span>
                  {row.targetSecondary && (
                    <small className="route-target-iface mono">{row.targetSecondary}</small>
                  )}
                </div>
              </td>
              <td>
                <div className="route-status-stack">
                  <span className={`badge ${row.lifecycle.tone}`}>
                    <i />
                    {row.lifecycle.primary}
                  </span>
                  {row.lifecycle.dirtyTag && (
                    <span className="badge draft">
                      <i />
                      {row.lifecycle.dirtyTag}
                    </span>
                  )}
                </div>
              </td>
              <td>
                <div className="row-actions route-row-actions">
                  <button type="button" className="link-btn" onClick={() => onEdit(row)}>
                    {tx('编辑')}
                  </button>
                  <button
                    type="button"
                    className="link-btn danger-link"
                    disabled={deletingRoute !== null}
                    onClick={() => onRequestDelete(row)}
                  >
                    <Trash2 size={14} />
                    {deletingRoute === row.name ? tx('删除中…') : tx('删除')}
                  </button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {filtered.length === 0 && <div className="empty compact-empty">{tx('没有匹配的路由')}</div>}
    </div>
  )
}

export function ResourcePage({
  onCountChange,
  locale,
  routeName,
  onRouteSelect,
}: {
  readonly onCountChange?: (count: number) => void
  readonly locale: Locale
  readonly routeName?: string
  readonly onRouteSelect: (name: string | null) => void
}) {
  const toast = useToast()
  const tx = (value: string) => translateText(locale, value)
  const title = pickText(locale, 'API 路由', 'API routes')
  const [rows, setRows] = useState<RouteRow[]>([])
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState<RouteFilter>('All')
  const [loading, setLoading] = useState(true)
  const [deletingRoute, setDeletingRoute] = useState<string | null>(null)
  const [pendingDeleteRow, setPendingDeleteRow] = useState<RouteRow | null>(null)
  const [error, setError] = useState('')
  const [historyOnly, setHistoryOnly] = useState<RouteBindingHistorySummary[]>([])
  const [historyDialog, setHistoryDialog] = useState<RouteHistoryDialogState | null>(null)
  const [editor, setEditor] = useState<{
    mode: 'create' | 'edit'
    name: string
    binding: RouteBinding | null
    loading: boolean
    published: boolean
    publishStatus: RouteBindingPublishStatus | null
  } | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const [draftBindings, publishedBindings, historySummaries] = await Promise.all([
        routeBindingApi.list('draft'),
        routeBindingApi.list('published'),
        routeBindingApi.historyList(),
      ])
      const published = new Map(
        publishedBindings.map((binding) => [binding.object.metadata.name, binding]),
      )
      const statuses = new Map(
        draftBindings.map((binding) => {
          const name = binding.object.metadata.name
          if (!binding.publishStatus) {
            throw new Error(`Route list did not include publish status for ${name}`)
          }
          return [name, binding.publishStatus] as const
        }),
      )
      setRows(
        draftBindings.map((binding) =>
          routeRow(binding, published, statuses.get(binding.object.metadata.name)!, locale),
        ),
      )
      const activeNames = new Set([
        ...draftBindings.map((binding) => binding.object.metadata.name),
        ...publishedBindings.map((binding) => binding.object.metadata.name),
      ])
      setHistoryOnly(historySummaries.filter((summary) => !activeNames.has(summary.name)))
      onCountChange?.(draftBindings.length)
    } catch (e) {
      setError(e instanceof Error ? e.message : translateText(locale, '加载路由失败'))
    } finally {
      setLoading(false)
    }
  }, [onCountChange, locale])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (!routeName) {
      setEditor((current) => (current?.mode === 'edit' ? null : current))
      return
    }
    let active = true
    setError('')
    setEditor({
      mode: 'edit',
      name: routeName,
      binding: null,
      loading: true,
      published: false,
      publishStatus: null,
    })
    void Promise.all([
      routeBindingApi.detail(routeName, 'draft'),
      routeBindingApi.status(routeName),
    ])
      .then(([binding, routeStatus]) => {
        if (!active) return
        setEditor({
          mode: 'edit',
          name: routeName,
          binding,
          loading: false,
          published: Boolean(routeStatus.publishedExists && !routeStatus.dirty),
          publishStatus: routeStatus,
        })
      })
      .catch((e: unknown) => {
        if (!active) return
        setError(e instanceof Error ? e.message : translateText(locale, '加载路由详情失败'))
        setEditor(null)
      })
    return () => {
      active = false
    }
  }, [routeName, locale])

  const counts = useMemo(
    () => ({
      All: rows.length,
      Active: rows.filter((row) => row.lifecycle.filterBucket === 'Active').length,
      Pending: rows.filter((row) => row.lifecycle.filterBucket === 'Pending').length,
      Disabled: rows.filter((row) => row.lifecycle.filterBucket === 'Disabled').length,
    }),
    [rows],
  )
  const filtered = useMemo(
    () =>
      rows.filter(
        (row) =>
          (status === 'All' || row.lifecycle.filterBucket === status) &&
          `${row.name} ${row.path} ${row.verb} ${row.targetSearch}`
            .toLowerCase()
            .includes(query.toLowerCase()),
      ),
    [query, rows, status],
  )

  const openCreate = () =>
    setEditor({
      mode: 'create',
      name: '',
      binding: null,
      loading: false,
      published: false,
      publishStatus: null,
    })

  const openEdit = (row: RouteRow) => onRouteSelect(row.binding.object.metadata.name)

  const confirmRemoveRoute = async () => {
    if (!pendingDeleteRow || deletingRoute !== null) return
    const name = pendingDeleteRow.binding.object.metadata.name
    setError('')
    setDeletingRoute(name)
    try {
      await routeBindingApi.remove(name, pendingDeleteRow.binding.revision)
      setPendingDeleteRow(null)
      toast.success(tx('路由已删除。'))
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : tx('删除路由失败'))
    } finally {
      setDeletingRoute(null)
    }
  }

  const openHistory = async (summary: RouteBindingHistorySummary) => {
    setHistoryDialog({
      name: summary.name,
      entries: [],
      loading: true,
      rollingBack: null,
      error: '',
    })
    try {
      const entries = await routeBindingApi.history(summary.name)
      setHistoryDialog({
        name: summary.name,
        entries,
        loading: false,
        rollingBack: null,
        error: '',
      })
    } catch (e) {
      setHistoryDialog(null)
      toast.error(e instanceof Error ? e.message : tx('加载路由历史失败'))
    }
  }

  const rollbackHistory = async (name: string, revision: string) => {
    if (historyDialog?.rollingBack != null) return
    setHistoryDialog((current) =>
      current ? { ...current, rollingBack: revision, error: '' } : current,
    )
    try {
      await routeBindingApi.rollback(name, revision, { expectedAbsent: true })
      setHistoryDialog(null)
      toast.success(tx('路由已恢复。'))
      await load()
    } catch (e) {
      const msg = e instanceof Error ? e.message : tx('回滚路由失败')
      setHistoryDialog((current) =>
        current ? { ...current, rollingBack: null, error: msg } : current,
      )
    }
  }

  if (editor) {
    return (
      <RouteBindingEditor
        locale={locale}
        mode={editor.mode}
        binding={editor.binding}
        loading={editor.loading}
        published={editor.published}
        publishStatus={editor.publishStatus}
        onBack={() => {
          setEditor(null)
          onRouteSelect(null)
          void load()
        }}
        onSaved={(saved) => {
          if (saved?.object.metadata.name && saved.object.metadata.name !== routeName)
            onRouteSelect(saved.object.metadata.name)
          return load()
        }}
      />
    )
  }

  return (
    <div className="page-resource route-prototype">
      <PageHeader
        title={title}
        description={pickText(
          locale,
          '通过 Pixiu Admin 管理 HTTP 路由入口与 Dubbo 后端映射。',
          'Manage HTTP route entries and Dubbo backend mappings through Pixiu Admin.',
        )}
        actions={
          <>
            <button type="button" className="secondary" onClick={() => void load()}>
              <RefreshCw size={14} />
              {tx('刷新')}
            </button>
            <button type="button" className="primary" onClick={openCreate}>
              <Plus size={15} />
              {pickText(locale, '新建 API 路由', 'Create API route')}
            </button>
          </>
        }
      />
      <div className="panel route-panel">
        <div className="toolbar">
          <label className="search">
            <Search size={16} />
            <input
              aria-label={pickText(
                locale,
                '搜索路由、路径或目标',
                'Search routes, paths, or targets',
              )}
              placeholder={pickText(
                locale,
                '搜索路由、路径或目标',
                'Search routes, paths, or targets',
              )}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <div className="filters">
            {(['All', 'Active', 'Pending', 'Disabled'] as const).map((value) => (
              <button
                type="button"
                key={value}
                className={`filter ${status === value ? 'active' : ''}`}
                onClick={() => setStatus(value)}
              >
                {routeFilterLabel(locale, value)} <span>{counts[value]}</span>
              </button>
            ))}
          </div>
        </div>
        <RouteTableSection
          locale={locale}
          loading={loading}
          error={error}
          rows={rows}
          filtered={filtered}
          deletingRoute={deletingRoute}
          onRetry={() => void load()}
          onCreate={openCreate}
          onEdit={openEdit}
          onRequestDelete={setPendingDeleteRow}
        />
      </div>
      {!loading && historyOnly.length > 0 && (
        <section className="panel route-diff-panel route-history-recovery-panel">
          <div className="panel-head">
            <div>
              <h2>{pickText(locale, '已删除路由历史', 'Deleted route history')}</h2>
              <span>
                {pickText(
                  locale,
                  '打开路由历史，可恢复此前发布过的版本。',
                  'Open a route history to restore one of its published revisions.',
                )}
              </span>
            </div>
          </div>
          <div className="route-diff-list">
            {historyOnly.map((summary) => (
              <div className="route-diff-row route-history-recovery-row" key={summary.name}>
                <code>{summary.name}</code>
                <div className="route-diff-value before">
                  <small>
                    {pickText(locale, '最近版本', 'Latest revision')} {summary.latestRevision}
                  </small>
                  <pre>{routeHistoryRecoveryStatusLabel(summary.deleted, locale)}</pre>
                </div>
                <div className="route-diff-value after">
                  <button
                    className="secondary"
                    type="button"
                    onClick={() => void openHistory(summary)}
                  >
                    {pickText(locale, '查看历史', 'View history')}
                  </button>
                </div>
              </div>
            ))}
          </div>
        </section>
      )}
      {historyDialog && (
        <dialog
          open
          className="drawer-backdrop"
          aria-modal="true"
          aria-labelledby="route-history-dialog-title"
        >
          <button
            className="drawer-backdrop-dismiss"
            type="button"
            aria-label={pickText(locale, '关闭路由历史', 'Close route history')}
            onClick={() => setHistoryDialog(null)}
          />
          <div className="drawer">
            <div className="drawer-head">
              <div>
                <h2 id="route-history-dialog-title">
                  {pickText(
                    locale,
                    `路由历史 · ${historyDialog.name}`,
                    `History · ${historyDialog.name}`,
                  )}
                </h2>
              </div>
              <button
                className="icon-btn"
                type="button"
                aria-label={pickText(locale, '关闭路由历史', 'Close route history')}
                onClick={() => setHistoryDialog(null)}
              >
                <X size={18} />
              </button>
            </div>
            <RouteBindingHistoryDialogBody
              isEnglish={locale === 'en-US'}
              loading={historyDialog.loading}
              error={historyDialog.error}
              entries={historyDialog.entries}
              busyRevision={historyDialog.rollingBack}
              onAction={(revision) => void rollbackHistory(historyDialog.name, revision)}
            />
          </div>
        </dialog>
      )}
      <ConfirmDialog
        open={Boolean(pendingDeleteRow)}
        locale={locale}
        title={
          pendingDeleteRow
            ? pickText(
                locale,
                `确认删除 API 路由“${pendingDeleteRow.name}”？`,
                `Delete API route “${pendingDeleteRow.name}”?`,
              )
            : ''
        }
        description={pickText(
          locale,
          '该操作会移除当前路由草稿与已发布配置；已发布过的路由仍可在下方历史记录中恢复。',
          'This removes the active draft and published route binding. Previously published routes can still be restored from history.',
        )}
        confirmLabel={
          deletingRoute !== null
            ? pickText(locale, '删除中…', 'Deleting…')
            : pickText(locale, '确认删除', 'Delete')
        }
        busy={deletingRoute !== null}
        onCancel={() => setPendingDeleteRow(null)}
        onConfirm={() => void confirmRemoveRoute()}
      />
    </div>
  )
}

export function RateLimitPage({ locale }: { readonly locale: Locale }) {
  const toast = useToast()
  const tx = (value: string) => translateText(locale, value)
  const [content, setContent] = useState('')
  const [exists, setExists] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const template =
    'resources:\n  - name: api\n    items:\n      - pattern: /api/*\nrules:\n  - flowRule:\n      resource: api\n      threshold: 100\n      enable: true\n'

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const value = await rateLimitApi.get()
      setContent(value || '')
      setExists(Boolean(value))
    } catch (e) {
      setContent(template)
      setExists(false)
      setError(
        e instanceof Error
          ? e.message
          : pickText(locale, '暂无限流配置', 'No rate limit configuration'),
      )
    } finally {
      setLoading(false)
    }
  }, [locale])

  useEffect(() => {
    void load()
  }, [load])

  const save = async () => {
    setSaving(true)
    try {
      await rateLimitApi.save(content, exists ? 'PUT' : 'POST')
      setExists(true)
      setError('')
      toast.success(tx('配置已保存。'))
    } catch (e) {
      setError(e instanceof Error ? e.message : tx('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const remove = async () => {
    setDeleting(true)
    try {
      await rateLimitApi.remove()
      setExists(false)
      setContent(template)
      setConfirmDeleteOpen(false)
      toast.success(tx('配置已删除。'))
    } catch (e) {
      setConfirmDeleteOpen(false)
      toast.error(e instanceof Error ? e.message : tx('删除失败'))
    } finally {
      setDeleting(false)
    }
  }

  return (
    <>
      <SingleYamlPage
        locale={locale}
        title={pickText(locale, '限流', 'Rate limiting')}
        desc={pickText(
          locale,
          '管理 Pixiu 全局限流过滤器配置。',
          'Manage Pixiu global rate-limit filter configuration.',
        )}
        content={content}
        loading={loading}
        error={error}
        exists={exists}
        saving={saving}
        onChange={setContent}
        onReload={() => void load()}
        onSave={() => void save()}
        onDelete={() => setConfirmDeleteOpen(true)}
      />
      <ConfirmDialog
        open={confirmDeleteOpen}
        locale={locale}
        title={pickText(
          locale,
          '确认删除全局限流配置？',
          'Delete global rate limit configuration?',
        )}
        description={pickText(
          locale,
          '删除后网关将不再应用当前全局限流规则。',
          'The gateway will stop applying the current global rate-limit rules.',
        )}
        confirmLabel={
          deleting
            ? pickText(locale, '删除中…', 'Deleting…')
            : pickText(locale, '确认删除', 'Delete')
        }
        busy={deleting}
        onCancel={() => setConfirmDeleteOpen(false)}
        onConfirm={() => void remove()}
      />
    </>
  )
}

export function OpaPage({ locale }: { readonly locale: Locale }) {
  const toast = useToast()
  const tx = (value: string) => translateText(locale, value)
  const [content, setContent] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setContent((await opaApi.get('policy_id=pixiu-authz')) || '')
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : pickText(
              locale,
              '无法连接 OPA 服务（127.0.0.1:8181）',
              'Unable to connect to OPA (127.0.0.1:8181)',
            ),
      )
    } finally {
      setLoading(false)
    }
  }, [locale])

  useEffect(() => {
    void load()
  }, [load])

  const save = async () => {
    setSaving(true)
    try {
      await opaApi.save({ policy_id: 'pixiu-authz', content })
      setError('')
      toast.success(tx('配置已保存。'))
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : pickText(locale, '保存 OPA 策略失败', 'Failed to save OPA policy'),
      )
    } finally {
      setSaving(false)
    }
  }

  const remove = async () => {
    setDeleting(true)
    try {
      await opaApi.remove('pixiu-authz')
      setContent('')
      setConfirmDeleteOpen(false)
      toast.success(tx('配置已删除。'))
    } catch (e) {
      setConfirmDeleteOpen(false)
      toast.error(e instanceof Error ? e.message : tx('删除失败'))
    } finally {
      setDeleting(false)
    }
  }

  return (
    <>
      <SingleYamlPage
        locale={locale}
        title={pickText(locale, 'OPA 策略', 'OPA policies')}
        desc={pickText(
          locale,
          '读取、更新或删除 Pixiu Admin 使用的 OPA 策略。',
          'Read, update, or delete the OPA policy used by Pixiu Admin.',
        )}
        content={content}
        loading={loading}
        error={error}
        exists={Boolean(content)}
        saving={saving}
        onChange={setContent}
        onReload={() => void load()}
        onSave={() => void save()}
        onDelete={() => setConfirmDeleteOpen(true)}
      />
      <ConfirmDialog
        open={confirmDeleteOpen}
        locale={locale}
        title={pickText(locale, '确认删除 pixiu-authz 策略？', 'Delete the pixiu-authz policy?')}
        description={pickText(
          locale,
          '删除后依赖该 OPA 策略的鉴权检查将失效。',
          'Authorization checks relying on this OPA policy will stop working.',
        )}
        confirmLabel={
          deleting
            ? pickText(locale, '删除中…', 'Deleting…')
            : pickText(locale, '确认删除', 'Delete')
        }
        busy={deleting}
        onCancel={() => setConfirmDeleteOpen(false)}
        onConfirm={() => void remove()}
      />
    </>
  )
}

export function BaseInfoPage({ locale }: { readonly locale: Locale }) {
  const toast = useToast()
  const tx = (value: string) => translateText(locale, value)
  const [content, setContent] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setContent((await baseApi.get()) || '')
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : pickText(locale, '无法读取基础配置', 'Unable to read base configuration'),
      )
    } finally {
      setLoading(false)
    }
  }, [locale])

  useEffect(() => {
    void load()
  }, [load])

  const save = async () => {
    setSaving(true)
    try {
      await baseApi.save(content)
      setError('')
      toast.success(tx('配置已保存。'))
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : pickText(locale, '保存基础配置失败', 'Failed to save base configuration'),
      )
    } finally {
      setSaving(false)
    }
  }

  return (
    <SingleYamlPage
      locale={locale}
      title={pickText(locale, '基础配置', 'Base configuration')}
      desc={pickText(
        locale,
        '读取和更新 Pixiu 网关的基础信息。',
        'Read and update Pixiu gateway base information.',
      )}
      content={content}
      loading={loading}
      error={error}
      exists={Boolean(content)}
      saving={saving}
      onChange={setContent}
      onReload={() => void load()}
      onSave={() => void save()}
      onDelete={() => undefined}
      hideDelete
    />
  )
}

function yamlSaveLabel(locale: Locale, saving: boolean, exists: boolean) {
  if (saving) return translateText(locale, '保存中…')
  if (exists) return pickText(locale, '保存更新', 'Save changes')
  return pickText(locale, '创建配置', 'Create configuration')
}

function SingleYamlPage({
  locale,
  title,
  desc,
  content,
  loading,
  error,
  exists,
  saving,
  onChange,
  onReload,
  onSave,
  onDelete,
  hideDelete,
}: {
  readonly locale: Locale
  readonly title: string
  readonly desc: string
  readonly content: string
  readonly loading: boolean
  readonly error: string
  readonly exists: boolean
  readonly saving: boolean
  readonly onChange: (v: string) => void
  readonly onReload: () => void
  readonly onSave: () => void
  readonly onDelete: () => void
  readonly hideDelete?: boolean
}) {
  const tx = (value: string) => translateText(locale, value)
  return (
    <div className="page-resource">
      <PageHeader
        title={title}
        description={desc}
        actions={
          <>
            <button type="button" className="secondary" onClick={onReload}>
              <RefreshCw size={14} />
              {tx('刷新')}
            </button>
            {!hideDelete && (
              <button type="button" className="secondary" disabled={!exists} onClick={onDelete}>
                <Trash2 size={14} />
                {tx('删除')}
              </button>
            )}
            <button type="button" className="primary" disabled={loading || saving} onClick={onSave}>
              <Save size={14} />
              {yamlSaveLabel(locale, saving, exists)}
            </button>
          </>
        }
      />
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2>{exists ? tx('已连接后端配置') : tx('尚未配置')}</h2>
            <span>{tx('配置将通过 Pixiu Admin API 保存。')}</span>
          </div>
          <Code2 size={18} />
        </div>
        {error && (
          <div className="alert-banner error" role="alert">
            <AlertCircle size={16} />
            <span>{error}</span>
          </div>
        )}
        {loading ? (
          <div className="loading-skeleton" style={{ margin: 0 }} />
        ) : (
          <textarea
            className="yaml-editor yaml-page"
            value={content}
            onChange={(e) => onChange(e.target.value)}
            spellCheck={false}
          />
        )}
      </div>
    </div>
  )
}
