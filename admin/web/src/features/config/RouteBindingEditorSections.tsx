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

import { useEffect, useState } from 'react'
import {
  AlertCircle,
  ArrowLeft,
  Check,
  CheckCircle2,
  Copy,
  Eye,
  FileCode2,
  GitCompareArrows,
  History,
  Info,
  Plus,
  Save,
  Send,
  Trash2,
} from 'lucide-react'
import { translateText } from '../../i18n'
import {
  classifyDiffChange,
  describeRouteDiffPath,
  formatParamSource,
  parseParamSource,
  type DiffChangeKind,
  type ParamSourceKind,
} from './routeDisplay'
import type {
  AdminRouteBindingObject,
  RouteBindingDiff,
  RouteBindingHistoryEntry,
  RouteBindingParam,
  RouteBindingPublishStatus,
} from '../../types/api'
import { RouteBindingHistoryList } from './RouteBindingHistory'
import { stringifyRouteBindingYaml } from './RouteBindingEditorModel'
import { YamlDiffView } from './YamlDiffView'

export type EditorTab = 'form' | 'preview' | 'diff' | 'history' | 'yaml'
export type BusyAction = '' | 'save' | 'publish' | 'validate' | 'preview' | 'diff' | 'delete'
export type Notice = { tone: 'success' | 'error'; text: string }
export type RouteEditorOptions = {
  readonly entryProtocols: string[]
  readonly httpMethods: string[]
  readonly paramTypes: string[]
}
export type IssueMessage = (path: string) => string
export type RouteEntry = AdminRouteBindingObject['spec']['entry']
export type RouteTarget = {
  application: string
  interface: string
  method: string
  version: string
  group: string
  timeout: string
}
type EditableTargetKey = keyof RouteTarget

type HeaderProps = {
  readonly isEnglish: boolean
  readonly routeLabel: string
  readonly entry: RouteEntry
  readonly publishStatus: RouteBindingPublishStatus | null
  readonly dirty: boolean
  readonly published: boolean
  readonly enabled: boolean
  readonly currentStatus: string
  readonly lifecycleStatus: string
  readonly busy: BusyAction
  readonly yamlError: string
  readonly actionsDisabled: boolean
  readonly canCopyLink: boolean
  readonly onBack: () => void
  readonly onValidate: () => void
  readonly onSave: () => void
  readonly onPublish: () => void
}

type TabsProps = {
  readonly isEnglish: boolean
  readonly activeTab: EditorTab
  readonly diffCount?: number
  readonly historyCount?: number
  readonly onChange: (tab: EditorTab) => void
}

type IdentityCardProps = {
  readonly isEnglish: boolean
  readonly mode: 'create' | 'edit'
  readonly entry: RouteEntry
  readonly name: string
  readonly enabled: boolean
  readonly issueMessage: IssueMessage
  readonly onNameChange: (value: string) => void
  readonly onPathChange: (value: string) => void
  readonly onMethodChange: (value: string) => void
  readonly onEnabledChange: (enabled: boolean) => void
  readonly entryProtocols: string[]
  readonly httpMethods: string[]
}

type TargetCardProps = {
  readonly isEnglish: boolean
  readonly target: RouteTarget
  readonly issueMessage: IssueMessage
  readonly onChange: (key: EditableTargetKey, value: string) => void
}

type ParamCardProps = {
  readonly isEnglish: boolean
  readonly params: RouteBindingParam[]
  readonly issueMessage: IssueMessage
  readonly paramTypes: string[]
  readonly onAdd: () => void
  readonly onUpdate: (index: number, patch: Partial<RouteBindingParam>) => void
  readonly onRemove: (index: number) => void
}

type DangerZoneCardProps = {
  readonly isEnglish: boolean
  readonly routeName: string
  readonly busy: BusyAction
  readonly onRequestDelete?: () => void
}

type FormViewProps = IdentityCardProps &
  TargetCardProps &
  ParamCardProps & {
    readonly busy: BusyAction
    readonly onRequestDelete?: () => void
  }

type DiffViewProps = {
  readonly isEnglish: boolean
  readonly diffData: RouteBindingDiff | null
  readonly needsSave: boolean
  readonly busy: BusyAction
  readonly onRefresh: () => void
  readonly onSaveAndDiff: () => void
}

type HistoryViewProps = {
  readonly isEnglish: boolean
  readonly entries: RouteBindingHistoryEntry[]
  readonly loading: boolean
  readonly canRollback: boolean
  readonly onRollback: (revision: string) => void
}

type PreviewViewProps = {
  readonly isEnglish: boolean
  readonly activeTab: 'preview' | 'yaml'
  readonly busy: BusyAction
  readonly previewYaml: string
  readonly routeYaml: string
  readonly yamlError: string
  readonly yamlDefaultsApplied: boolean
  readonly onApplyYaml: () => void
  readonly onChangeYaml: (value: string) => void
  readonly onPreview: () => void
}

type ContentProps = {
  readonly isEnglish: boolean
  readonly loading: boolean
  readonly activeTab: EditorTab
  readonly mode: 'create' | 'edit'
  readonly object: AdminRouteBindingObject
  readonly busy: BusyAction
  readonly diffData: RouteBindingDiff | null
  readonly needsSaveForDiff: boolean
  readonly previewYaml: string
  readonly routeYaml: string
  readonly yamlError: string
  readonly yamlDefaultsApplied: boolean
  readonly options?: RouteEditorOptions
  readonly issueMessage: IssueMessage
  readonly onNameChange: (value: string) => void
  readonly onEntryChange: (key: 'path' | 'method', value: string) => void
  readonly onTargetChange: (key: EditableTargetKey, value: string) => void
  readonly onParamAdd: () => void
  readonly onParamUpdate: (index: number, patch: Partial<RouteBindingParam>) => void
  readonly onParamRemove: (index: number) => void
  readonly onEnabledChange: (enabled: boolean) => void
  readonly onRequestDelete?: () => void
  readonly onRefreshDiff: () => void
  readonly onSaveAndDiff: () => void
  readonly onApplyYaml: () => void
  readonly onChangeYaml: (value: string) => void
  readonly onPreview: () => void
  readonly historyEntries: RouteBindingHistoryEntry[]
  readonly historyLoading: boolean
  readonly canRollback: boolean
  readonly onRollback: (revision: string) => void
}

function actionLabel(
  isEnglish: boolean,
  busy: BusyAction,
  action: Exclude<BusyAction, ''>,
  idleLabel: string,
) {
  if (busy !== action) return idleLabel
  const labels: Record<Exclude<BusyAction, ''>, [string, string]> = {
    save: ['Saving...', '保存中...'],
    publish: ['Publishing...', '发布中...'],
    validate: ['Checking...', '校验中...'],
    preview: ['Generating...', '生成中...'],
    diff: ['Loading...', '加载中...'],
    delete: ['Deleting...', '删除中...'],
  }
  return isEnglish ? labels[action][0] : labels[action][1]
}

function routeNameHelp(isEnglish: boolean, mode: 'create' | 'edit') {
  if (mode === 'edit')
    return isEnglish ? 'The key stays stable while editing.' : '编辑时保持路由键稳定。'
  return isEnglish
    ? 'Used as the AdminRouteBinding metadata.name.'
    : '对应 AdminRouteBinding 的 metadata.name。'
}

function previewTitle(isEnglish: boolean, activeTab: 'preview' | 'yaml') {
  if (activeTab === 'yaml') return 'YAML'
  return isEnglish ? 'Runtime preview' : '运行时预览'
}

function previewDescription(isEnglish: boolean, activeTab: 'preview' | 'yaml') {
  if (activeTab === 'yaml') {
    return isEnglish
      ? 'Edit the AdminRouteBinding source. Valid changes sync back to the form.'
      : '编辑 AdminRouteBinding 源配置，语法有效的改动会同步回表单。'
  }
  return isEnglish
    ? 'Generated by the current AdminRouteBinding compiler.'
    : '由当前 AdminRouteBinding 编译器生成。'
}

function routeStateClass(dirty: boolean, published: boolean) {
  if (dirty || !published) return 'draft'
  return 'published'
}

function yamlSyncLabel(isEnglish: boolean, yamlError: string, defaultsApplied: boolean) {
  if (yamlError) return isEnglish ? 'Invalid YAML / schema' : 'YAML / Schema 错误'
  if (defaultsApplied) {
    return isEnglish ? 'Form synced · schema defaults applied' : '表单已同步 · 已应用 Schema 默认值'
  }
  return isEnglish ? 'Synced with form' : '已与表单同步'
}

function yamlSyncClass(yamlError: string) {
  return yamlError ? 'error' : 'synced'
}

type CopyState = 'idle' | 'copied' | 'error'

function copyStateLabel(copyState: CopyState, isEnglish: boolean) {
  if (copyState === 'copied') return isEnglish ? 'Copied' : '已复制'
  if (copyState === 'error') return isEnglish ? 'Copy failed' : '复制失败'
  return isEnglish ? 'Copy link' : '复制链接'
}

async function copyCurrentLocationToClipboard() {
  if (!navigator.clipboard?.writeText) throw new Error('Clipboard API unavailable')
  await navigator.clipboard.writeText(window.location.href)
}

export function RouteEditorHeader({
  isEnglish,
  routeLabel,
  entry,
  publishStatus,
  dirty,
  published,
  enabled,
  currentStatus,
  lifecycleStatus,
  busy,
  yamlError,
  actionsDisabled,
  canCopyLink,
  onBack,
  onValidate,
  onSave,
  onPublish,
}: HeaderProps) {
  const [copyState, setCopyState] = useState<CopyState>('idle')
  useEffect(() => setCopyState('idle'), [routeLabel])
  const copyLink = async () => {
    try {
      await copyCurrentLocationToClipboard()
      setCopyState('copied')
    } catch {
      setCopyState('error')
    }
  }
  return (
    <>
      <div className="route-editor-backbar">
        <button className="route-editor-back" type="button" onClick={onBack}>
          <ArrowLeft size={15} />
          {isEnglish ? 'Back to API routes' : '返回 API 路由'}
        </button>
        <div
          className="route-editor-revisions"
          aria-label={isEnglish ? 'Route revisions' : '路由版本'}
        >
          {canCopyLink && (
            <button className="secondary route-copy-link" type="button" onClick={copyLink}>
              {copyState === 'copied' ? <Check size={13} /> : <Copy size={13} />}
              <span role="status" aria-live="polite">
                {copyStateLabel(copyState, isEnglish)}
              </span>
            </button>
          )}
          <span className="route-revision draft">
            {isEnglish ? 'Draft rev' : '草稿 rev'} {publishStatus?.draftRevision || '-'}
          </span>
          <span className="route-revision published">
            {isEnglish ? 'Published rev' : '已发布 rev'} {publishStatus?.publishedRevision || '-'}
          </span>
        </div>
      </div>

      <div className="route-editor-titlebar">
        <div>
          <h1>{routeLabel}</h1>
          <div className="route-editor-summary">
            <span className={`method ${entry.method.toLowerCase()}`}>{entry.method || 'GET'}</span>
            <span className="route-editor-path">
              {entry.path || (isEnglish ? 'Path required' : '需要填写路径')}
            </span>
            <span className={`route-editor-state ${routeStateClass(dirty, published)}`}>
              <i /> {currentStatus}
            </span>
            <span className={`route-editor-lifecycle ${enabled ? 'enabled' : 'disabled'}`}>
              <i /> {lifecycleStatus}
            </span>
          </div>
        </div>
        <div className="route-editor-actions">
          <button
            className="secondary"
            type="button"
            disabled={busy !== '' || Boolean(yamlError) || actionsDisabled}
            onClick={onValidate}
          >
            <CheckCircle2 size={14} />
            {actionLabel(
              isEnglish,
              busy,
              'validate',
              translateText(isEnglish ? 'en-US' : 'zh-CN', '校验'),
            )}
          </button>
          <button
            className="secondary"
            type="button"
            disabled={busy !== '' || Boolean(yamlError) || actionsDisabled}
            onClick={onSave}
          >
            <Save size={14} />
            {actionLabel(isEnglish, busy, 'save', isEnglish ? 'Save draft' : '保存草稿')}
          </button>
          <button
            className="primary"
            type="button"
            disabled={busy !== '' || Boolean(yamlError) || actionsDisabled}
            onClick={onPublish}
          >
            <Send size={14} />
            {actionLabel(isEnglish, busy, 'publish', isEnglish ? 'Publish' : '发布')}
          </button>
        </div>
      </div>
    </>
  )
}

type ContractProps = {
  readonly isEnglish: boolean
}

export function RouteEditorContract({ isEnglish }: ContractProps) {
  return (
    <details className="route-editor-contract-details">
      <summary>
        <Info size={14} />
        <span className="route-contract-mark">{isEnglish ? 'ATOMIC PUBLISH' : '原子发布说明'}</span>
        <span className="route-contract-summary-hint">
          {isEnglish
            ? 'Save updates draft only; Publish commits this route atomically.'
            : '保存仅更新草稿；发布将按单条路由原子写入网关配置（点击展开详情）。'}
        </span>
      </summary>
      <p>
        {isEnglish
          ? 'Saving updates this route draft. Publishing replaces only this route in one etcd transaction; runtime loading is not acknowledged here.'
          : '保存只更新当前路由草稿。发布会通过一次 etcd 事务只替换当前路由；此处不代表 Pixiu 运行时已完成加载确认。'}
      </p>
    </details>
  )
}

type NoticeProps = {
  readonly notice: Notice
}

export function RouteEditorNotice({ notice }: NoticeProps) {
  if (notice.tone === 'error') {
    return (
      <div className="route-editor-notice error" role="alert">
        <AlertCircle size={16} />
        <span>{notice.text}</span>
      </div>
    )
  }
  return (
    <output className="route-editor-notice success">
      <CheckCircle2 size={16} />
      <span>{notice.text}</span>
    </output>
  )
}

export function RouteEditorTabs({
  isEnglish,
  activeTab,
  diffCount,
  historyCount,
  onChange,
}: TabsProps) {
  return (
    <div
      className="route-editor-tabs"
      role="tablist"
      aria-label={isEnglish ? 'Route editor views' : '路由编辑视图'}
    >
      <button
        className={activeTab === 'form' ? 'active' : ''}
        type="button"
        role="tab"
        aria-selected={activeTab === 'form'}
        onClick={() => onChange('form')}
      >
        {isEnglish ? 'Form' : '表单'}
      </button>
      <button
        className={activeTab === 'diff' ? 'active' : ''}
        type="button"
        role="tab"
        aria-selected={activeTab === 'diff'}
        onClick={() => onChange('diff')}
      >
        <GitCompareArrows size={14} /> Diff
        {typeof diffCount === 'number' && diffCount > 0 && (
          <em className="tab-count">{diffCount}</em>
        )}
      </button>
      <button
        className={activeTab === 'history' ? 'active' : ''}
        type="button"
        role="tab"
        aria-selected={activeTab === 'history'}
        onClick={() => onChange('history')}
      >
        <History size={14} /> {isEnglish ? 'History' : '历史'}
        {typeof historyCount === 'number' && historyCount > 0 && (
          <em className="tab-count">{historyCount}</em>
        )}
      </button>
      <button
        className={activeTab === 'preview' ? 'active' : ''}
        type="button"
        role="tab"
        aria-selected={activeTab === 'preview'}
        onClick={() => onChange('preview')}
      >
        <Eye size={14} /> {isEnglish ? 'Preview' : '预览'}
      </button>
      <button
        className={activeTab === 'yaml' ? 'active' : ''}
        type="button"
        role="tab"
        aria-selected={activeTab === 'yaml'}
        onClick={() => onChange('yaml')}
      >
        <FileCode2 size={14} /> YAML
      </button>
    </div>
  )
}

function routeToggleStatusLabel(enabled: boolean, isEnglish: boolean): string {
  if (enabled) return isEnglish ? 'Enabled' : '已开启'
  return isEnglish ? 'Paused' : '已关闭'
}

function RouteIdentityCard({
  isEnglish,
  mode,
  entry,
  name,
  enabled,
  issueMessage,
  onNameChange,
  onPathChange,
  onMethodChange,
  onEnabledChange,
  entryProtocols,
  httpMethods,
}: IdentityCardProps) {
  const nameIssue = issueMessage('metadata.name')
  const pathIssue = issueMessage('spec.entry.path')
  const methodIssue = issueMessage('spec.entry.method')
  return (
    <section className="panel route-editor-card">
      <div className="panel-head">
        <div>
          <h2>{isEnglish ? 'Identity and entry' : '身份与入口'}</h2>
          <span>
            {isEnglish
              ? 'Define the HTTP route exposed by Pixiu.'
              : '定义 Pixiu 对外暴露的 HTTP 路由。'}
          </span>
        </div>
      </div>
      <div className="route-entry-fields">
        <label className="route-field">
          <span>{isEnglish ? 'Route name' : '路由名称'}</span>
          <input
            value={name}
            readOnly={mode === 'edit'}
            aria-invalid={Boolean(nameIssue)}
            aria-describedby="route-name-help route-name-error"
            placeholder="create-user"
            onChange={(event) => onNameChange(event.target.value)}
          />
          <small id="route-name-help">{routeNameHelp(isEnglish, mode)}</small>
          {nameIssue && (
            <small id="route-name-error" className="route-field-error">
              {nameIssue}
            </small>
          )}
        </label>
        <label className="route-field">
          <span>{isEnglish ? 'Entry protocol' : '入口协议'}</span>
          <select value={entry.protocol} disabled>
            {entryProtocols.map((protocol) => (
              <option key={protocol} value={protocol}>
                {protocol.toUpperCase()}
              </option>
            ))}
          </select>
          <small>
            {isEnglish ? 'The current schema accepts HTTP only.' : '当前 schema 仅支持 HTTP。'}
          </small>
        </label>
        <label className="route-field route-field-wide">
          <span>{isEnglish ? 'Path' : '路径'}</span>
          <input
            value={entry.path}
            aria-invalid={Boolean(pathIssue)}
            placeholder="/api/v1/users/:id"
            onChange={(event) => onPathChange(event.target.value)}
          />
          {pathIssue && <small className="route-field-error">{pathIssue}</small>}
        </label>
        <fieldset className="route-field route-field-wide route-method-fieldset">
          <legend>{isEnglish ? 'HTTP method' : '请求方法'}</legend>
          <div className="route-method-options">
            {httpMethods.map((method) => (
              <button
                className={entry.method === method ? 'active' : ''}
                key={method}
                type="button"
                aria-pressed={entry.method === method}
                onClick={() => onMethodChange(method)}
              >
                {method}
              </button>
            ))}
          </div>
          {methodIssue && <small className="route-field-error">{methodIssue}</small>}
        </fieldset>
      </div>
      <div className="route-inline-toggle">
        <div className="route-inline-toggle-copy">
          <strong>{isEnglish ? 'Enable route on publish' : '启用路由'}</strong>
          <small>
            {isEnglish
              ? 'Disabling and publishing pauses traffic matching while keeping this route configuration.'
              : '关闭并发布后将暂停匹配流量，但保留路由配置本身。'}
          </small>
        </div>
        <label className="route-switch">
          <input
            type="checkbox"
            checked={enabled}
            aria-label={isEnglish ? 'Enable route' : '启用路由'}
            onChange={(event) => onEnabledChange(event.target.checked)}
          />
          <span className="route-switch-track" />
          <span>{routeToggleStatusLabel(enabled, isEnglish)}</span>
        </label>
      </div>
    </section>
  )
}

type TargetFieldProps = {
  readonly label: string
  readonly value: string
  readonly placeholder: string
  readonly issue: string
  readonly onChange: (value: string) => void
}

function TargetField({ label, value, placeholder, issue, onChange }: TargetFieldProps) {
  return (
    <label className="route-field">
      <span>{label}</span>
      <input
        value={value}
        placeholder={placeholder}
        onChange={(event) => onChange(event.target.value)}
      />
      {issue && <small className="route-field-error">{issue}</small>}
    </label>
  )
}

function RouteTargetCard({ isEnglish, target, issueMessage, onChange }: TargetCardProps) {
  const fields: Array<{
    key: EditableTargetKey
    label: string
    placeholder: string
    issuePath: string
  }> = [
    {
      key: 'application',
      label: isEnglish ? 'Application' : '应用名（Application）',
      placeholder: 'UserProvider',
      issuePath: 'spec.serviceSelection.application',
    },
    {
      key: 'interface',
      label: isEnglish ? 'Interface' : 'Dubbo 接口（Interface）',
      placeholder: 'com.example.user.UserService',
      issuePath: 'spec.serviceSelection.interface',
    },
    {
      key: 'method',
      label: isEnglish ? 'Method' : '方法名（Method）',
      placeholder: 'GetUser',
      issuePath: 'spec.invocation.method',
    },
    {
      key: 'group',
      label: isEnglish ? 'Group' : '分组（Group）',
      placeholder: 'stable',
      issuePath: '',
    },
    {
      key: 'version',
      label: isEnglish ? 'Version' : '版本（Version）',
      placeholder: '1.0.0',
      issuePath: '',
    },
    {
      key: 'timeout',
      label: isEnglish ? 'Timeout' : '超时时间（Timeout）',
      placeholder: '1s',
      issuePath: 'spec.invocation.timeout',
    },
  ]
  return (
    <section className="panel route-editor-card">
      <div className="panel-head">
        <div>
          <h2>{isEnglish ? 'Backend target' : '后端目标'}</h2>
          <span>
            {isEnglish
              ? 'Services are resolved from registries configured on the listener.'
              : '服务通过 Listener 上配置的注册中心发现。'}
          </span>
        </div>
      </div>
      <div className="route-target-fields">
        {fields.map((field) => (
          <TargetField
            key={field.key}
            label={field.label}
            value={target[field.key]}
            placeholder={field.placeholder}
            issue={field.issuePath ? issueMessage(field.issuePath) : ''}
            onChange={(value) => onChange(field.key, value)}
          />
        ))}
      </div>
    </section>
  )
}

type ParamRowProps = {
  readonly isEnglish: boolean
  readonly param: RouteBindingParam
  readonly index: number
  readonly issueMessage: IssueMessage
  readonly types: string[]
  readonly onUpdate: (index: number, patch: Partial<RouteBindingParam>) => void
  readonly onRemove: (index: number) => void
}

const PARAM_SOURCE_OPTIONS: Array<{
  readonly kind: ParamSourceKind
  readonly zh: string
  readonly en: string
  readonly placeholder: string
}> = [
  { kind: 'uri', zh: '路径参数 (uri.)', en: 'Path (uri.)', placeholder: 'id' },
  {
    kind: 'queryStrings',
    zh: '查询参数 (queryStrings.)',
    en: 'Query (queryStrings.)',
    placeholder: 'page',
  },
  { kind: 'headers', zh: '请求头 (headers.)', en: 'Header (headers.)', placeholder: 'X-User-Id' },
  {
    kind: 'requestBody',
    zh: '请求体 (requestBody.)',
    en: 'Body (requestBody.)',
    placeholder: 'user.name',
  },
  { kind: 'custom', zh: '自定义表达式', en: 'Custom expression', placeholder: 'queryStrings.page' },
]

function RouteParamRow({
  isEnglish,
  param,
  index,
  issueMessage,
  types,
  onUpdate,
  onRemove,
}: ParamRowProps) {
  const fromIssue = issueMessage(`spec.invocation.parameters[${index}].from`)
  const toIssue = issueMessage(`spec.invocation.parameters[${index}].to`)
  const typeIssue = issueMessage(`spec.invocation.parameters[${index}].type`)
  const parsed = parseParamSource(param.from)
  const activeOption =
    PARAM_SOURCE_OPTIONS.find((item) => item.kind === parsed.kind) ?? PARAM_SOURCE_OPTIONS[0]

  const handleKindChange = (nextKind: ParamSourceKind) => {
    const nextFrom = formatParamSource(nextKind, parsed.key)
    onUpdate(index, { from: nextFrom })
  }

  const handleKeyChange = (nextKey: string) => {
    onUpdate(index, { from: formatParamSource(parsed.kind, nextKey) })
  }

  return (
    <div className="route-param-row">
      <div className="route-param-field">
        <span>{isEnglish ? 'HTTP source' : 'HTTP 来源'}</span>
        <div className="route-param-source-group">
          <select
            aria-label={isEnglish ? 'HTTP parameter location' : 'HTTP 来源类型'}
            value={parsed.kind}
            onChange={(event) => handleKindChange(event.target.value as ParamSourceKind)}
          >
            {PARAM_SOURCE_OPTIONS.map((option) => (
              <option key={option.kind} value={option.kind}>
                {isEnglish ? option.en : option.zh}
              </option>
            ))}
          </select>
          <input
            aria-label={isEnglish ? 'HTTP parameter name' : 'HTTP 参数名'}
            value={parsed.key}
            aria-invalid={Boolean(fromIssue)}
            placeholder={activeOption.placeholder}
            onChange={(event) => handleKeyChange(event.target.value)}
          />
        </div>
        {fromIssue && <small className="route-field-error">{fromIssue}</small>}
      </div>
      <label className="route-param-field">
        <span>{isEnglish ? 'Argument index' : '参数位置'}</span>
        <input
          type="number"
          min="0"
          value={param.to}
          aria-invalid={Boolean(toIssue)}
          onChange={(event) => onUpdate(index, { to: Number(event.target.value) })}
        />
        {toIssue && <small className="route-field-error">{toIssue}</small>}
      </label>
      <label className="route-param-field">
        <span>{isEnglish ? 'Dubbo type' : 'Dubbo 类型'}</span>
        <select
          value={param.type}
          onChange={(event) => onUpdate(index, { type: event.target.value })}
        >
          {types.map((type) => (
            <option key={type} value={type}>
              {type}
            </option>
          ))}
        </select>
        {typeIssue && <small className="route-field-error">{typeIssue}</small>}
      </label>
      <button
        className="route-icon-action"
        type="button"
        aria-label={isEnglish ? `Remove parameter ${index + 1}` : `删除第 ${index + 1} 个参数`}
        onClick={() => onRemove(index)}
      >
        <Trash2 size={15} />
      </button>
    </div>
  )
}

let nextParamRowId = 0

function createParamRowKey(): string {
  nextParamRowId += 1
  return `route-param-row-${nextParamRowId}`
}

function useStableRowKeys(count: number) {
  const [rowKeys, setRowKeys] = useState<string[]>(() =>
    Array.from({ length: count }, createParamRowKey),
  )

  let keys = rowKeys
  if (rowKeys.length < count) {
    keys = [...rowKeys, ...Array.from({ length: count - rowKeys.length }, createParamRowKey)]
    setRowKeys(keys)
  } else if (rowKeys.length > count) {
    keys = rowKeys.slice(0, count)
    setRowKeys(keys)
  }

  const appendKey = () => setRowKeys((current) => [...current, createParamRowKey()])
  const removeKey = (index: number) =>
    setRowKeys((current) => current.filter((_, rowIndex) => rowIndex !== index))

  return { keys, appendKey, removeKey }
}

function RouteParamsCard({
  isEnglish,
  params,
  issueMessage,
  paramTypes,
  onAdd,
  onUpdate,
  onRemove,
}: ParamCardProps) {
  const { keys, appendKey, removeKey } = useStableRowKeys(params.length)
  const paramRows = params.map((param, index) => ({
    rowKey: keys[index],
    param,
    index,
  }))

  const handleAdd = () => {
    appendKey()
    onAdd()
  }

  const handleRemove = (index: number) => {
    removeKey(index)
    onRemove(index)
  }

  return (
    <section className="panel route-param-panel">
      <div className="panel-head route-param-head">
        <div>
          <h2>{isEnglish ? 'Inbound request' : '入站请求'}</h2>
          <span>
            {isEnglish
              ? 'Map HTTP values to zero-based Dubbo argument indexes.'
              : '将 HTTP 参数映射到从 0 开始的 Dubbo 参数位置。'}
          </span>
        </div>
        <button className="secondary route-add-param" type="button" onClick={handleAdd}>
          <Plus size={14} /> {isEnglish ? 'Add parameter' : '添加参数'}
        </button>
      </div>
      <div className="route-param-table">
        {params.length === 0 ? (
          <div className="route-param-empty">
            <span>{isEnglish ? 'No parameter mappings yet.' : '暂未配置参数映射。'}</span>
            <small>
              {isEnglish
                ? 'Add a mapping when the Dubbo method expects HTTP input.'
                : '当 Dubbo 方法需要接收 HTTP 参数时，再添加映射。'}
            </small>
          </div>
        ) : (
          <>
            <div className="route-param-header" aria-hidden="true">
              <span>{isEnglish ? 'HTTP source' : 'HTTP 来源'}</span>
              <span>{isEnglish ? 'Argument index' : '参数位置'}</span>
              <span>{isEnglish ? 'Dubbo type' : 'Dubbo 类型'}</span>
              <span />
            </div>
            {paramRows.map(({ rowKey, param, index }) => (
              <RouteParamRow
                key={rowKey}
                isEnglish={isEnglish}
                param={param}
                index={index}
                issueMessage={issueMessage}
                types={paramTypes}
                onUpdate={onUpdate}
                onRemove={handleRemove}
              />
            ))}
          </>
        )}
      </div>
    </section>
  )
}

function RouteDangerZoneCard({ isEnglish, routeName, busy, onRequestDelete }: DangerZoneCardProps) {
  if (!onRequestDelete) return null
  return (
    <section className="panel danger-zone-panel">
      <div className="panel-head">
        <div>
          <h2>{isEnglish ? 'Danger zone' : '危险操作'}</h2>
          <span>
            {isEnglish
              ? 'Destructive actions for this route. Confirm the impact before continuing.'
              : '针对当前路由的删除操作，请确认影响范围后再执行。'}
          </span>
        </div>
      </div>
      <div className="danger-zone-list">
        <div className="danger-zone-row">
          <div className="danger-zone-copy">
            <strong>{isEnglish ? 'Delete route' : '删除路由'}</strong>
            <small>
              {isEnglish
                ? `Removes draft and published config for “${routeName}”. Published history remains recoverable on the routes list.`
                : `移除路由「${routeName}」的草稿与已发布配置，发布历史将保留以便在列表页恢复。`}
            </small>
          </div>
          <button
            type="button"
            className="secondary danger-outline-btn"
            disabled={busy !== ''}
            onClick={onRequestDelete}
          >
            <Trash2 size={14} aria-hidden="true" />
            {actionLabel(isEnglish, busy, 'delete', isEnglish ? 'Delete route' : '删除路由')}
          </button>
        </div>
      </div>
    </section>
  )
}

function RouteFormView(props: FormViewProps) {
  const {
    isEnglish,
    mode,
    entry,
    name,
    target,
    params,
    enabled,
    busy,
    issueMessage,
    entryProtocols,
    httpMethods,
    paramTypes,
    onNameChange,
    onPathChange,
    onMethodChange,
    onChange,
    onAdd,
    onUpdate,
    onRemove,
    onEnabledChange,
    onRequestDelete,
  } = props
  return (
    <>
      <div className="route-editor-layout">
        <RouteIdentityCard
          isEnglish={isEnglish}
          mode={mode}
          entry={entry}
          name={name}
          enabled={enabled}
          issueMessage={issueMessage}
          onNameChange={onNameChange}
          onPathChange={onPathChange}
          onMethodChange={onMethodChange}
          onEnabledChange={onEnabledChange}
          entryProtocols={entryProtocols}
          httpMethods={httpMethods}
        />
        <RouteTargetCard
          isEnglish={isEnglish}
          target={target}
          issueMessage={issueMessage}
          onChange={onChange}
        />
      </div>
      <RouteParamsCard
        isEnglish={isEnglish}
        params={params}
        issueMessage={issueMessage}
        paramTypes={paramTypes}
        onAdd={onAdd}
        onUpdate={onUpdate}
        onRemove={onRemove}
      />
      {mode === 'edit' && (
        <RouteDangerZoneCard
          isEnglish={isEnglish}
          routeName={name}
          busy={busy}
          onRequestDelete={onRequestDelete}
        />
      )}
    </>
  )
}

function diffKindLabel(kind: DiffChangeKind, isEnglish: boolean): string {
  if (kind === 'added') return isEnglish ? 'Added' : '新增'
  if (kind === 'removed') return isEnglish ? 'Removed' : '移除'
  return isEnglish ? 'Modified' : '修改'
}

function saveAndDiffLabel(busy: BusyAction, isEnglish: boolean): string {
  if (busy === 'save') return isEnglish ? 'Saving…' : '保存中…'
  return isEnglish ? 'Save draft & compare' : '保存草稿并对比'
}

function DiffRow({
  isEnglish,
  change,
}: {
  readonly isEnglish: boolean
  readonly change: RouteBindingDiff['changes'][number]
}) {
  const kind = classifyDiffChange(change)
  const label = describeRouteDiffPath(change.path, isEnglish)
  return (
    <div className="route-diff-row" key={change.path}>
      <div className="route-diff-field">
        <div className="route-diff-field-head">
          <strong>{label}</strong>
          <span className={`diff-kind-tag ${kind}`}>{diffKindLabel(kind, isEnglish)}</span>
        </div>
        <code>{change.path}</code>
      </div>
      <div className="route-diff-value before">
        <small>{isEnglish ? 'Published' : '已发布'}</small>
        <pre>{formatDiffValue(change.before)}</pre>
      </div>
      <div className="route-diff-value after">
        <small>{isEnglish ? 'Draft' : '草稿'}</small>
        <pre>{formatDiffValue(change.after)}</pre>
      </div>
    </div>
  )
}

function RouteDiffSummary({
  isEnglish,
  diffData,
}: {
  readonly isEnglish: boolean
  readonly diffData: RouteBindingDiff
}) {
  const counts = diffData.changes.reduce(
    (acc, change) => {
      acc[classifyDiffChange(change)] += 1
      return acc
    },
    { added: 0, modified: 0, removed: 0 },
  )
  const firstPublish = !diffData.published
  return (
    <div className="route-diff-summary">
      <strong>
        {isEnglish
          ? `${diffData.changes.length} field change(s)`
          : `共 ${diffData.changes.length} 项配置变更`}
      </strong>
      {firstPublish && (
        <span className="badge draft">
          <i />
          {isEnglish ? 'First publication preview' : '首次发布预览'}
        </span>
      )}
      <div className="route-diff-counters">
        {counts.added > 0 && (
          <span className="diff-kind-tag added">
            +{counts.added} {isEnglish ? 'added' : '新增'}
          </span>
        )}
        {counts.modified > 0 && (
          <span className="diff-kind-tag modified">
            ~{counts.modified} {isEnglish ? 'modified' : '修改'}
          </span>
        )}
        {counts.removed > 0 && (
          <span className="diff-kind-tag removed">
            -{counts.removed} {isEnglish ? 'removed' : '移除'}
          </span>
        )}
      </div>
    </div>
  )
}

type DiffViewMode = 'yaml' | 'fields'

function RouteDiffEmptyState({
  isEnglish,
  needsSave,
  busy,
  hasDiffData,
  onSaveAndDiff,
}: Readonly<{
  isEnglish: boolean
  needsSave: boolean
  busy: BusyAction
  hasDiffData: boolean
  onSaveAndDiff: () => void
}>) {
  if (needsSave) {
    return (
      <div className="route-diff-empty">
        <Save size={22} />
        <b>
          {isEnglish
            ? 'Save draft to compare against the published version'
            : '当前表单有未保存改动'}
        </b>
        <span>
          {isEnglish
            ? 'Diff compares the saved draft in etcd with the currently published snapshot.'
            : '保存草稿后即可对比草稿与当前已发布版本之间的逐项差异。'}
        </span>
        <button type="button" className="primary" disabled={busy !== ''} onClick={onSaveAndDiff}>
          <Save size={14} />
          {saveAndDiffLabel(busy, isEnglish)}
        </button>
      </div>
    )
  }
  if (!hasDiffData) {
    if (busy === 'diff') {
      return (
        <div className="route-diff-empty">
          <div className="loading-skeleton" style={{ width: '100%', margin: 0 }} />
        </div>
      )
    }
    return (
      <div className="route-diff-empty">
        <GitCompareArrows size={22} />
        <b>{isEnglish ? 'Diff is not loaded' : '尚未加载 Diff'}</b>
      </div>
    )
  }
  return (
    <div className="route-diff-empty">
      <CheckCircle2 size={22} />
      <b>{isEnglish ? 'No unpublished changes' : '当前路由没有未发布改动'}</b>
      <span>
        {isEnglish
          ? 'The draft and published versions are identical.'
          : '草稿版本与已发布版本内容一致。'}
      </span>
    </div>
  )
}

function RouteDiffContent({
  isEnglish,
  diffData,
  viewMode,
  needsSave,
  busy,
  onSaveAndDiff,
}: Pick<DiffViewProps, 'isEnglish' | 'diffData' | 'needsSave' | 'busy' | 'onSaveAndDiff'> & {
  readonly viewMode: DiffViewMode
}) {
  if (needsSave || !diffData || diffData.changes.length === 0) {
    return (
      <RouteDiffEmptyState
        isEnglish={isEnglish}
        needsSave={needsSave}
        busy={busy}
        hasDiffData={Boolean(diffData)}
        onSaveAndDiff={onSaveAndDiff}
      />
    )
  }

  const beforeYaml = diffData.published ? stringifyRouteBindingYaml(diffData.published.object) : ''
  const afterYaml = diffData.draft ? stringifyRouteBindingYaml(diffData.draft.object) : ''

  return (
    <>
      <RouteDiffSummary isEnglish={isEnglish} diffData={diffData} />
      {viewMode === 'yaml' ? (
        <div className="route-diff-yaml-wrap">
          <YamlDiffView beforeYaml={beforeYaml} afterYaml={afterYaml} isEnglish={isEnglish} />
        </div>
      ) : (
        <div className="route-diff-list">
          {diffData.changes.map((change) => (
            <DiffRow key={change.path} isEnglish={isEnglish} change={change} />
          ))}
        </div>
      )}
    </>
  )
}

function RouteDiffView({
  isEnglish,
  diffData,
  needsSave,
  busy,
  onRefresh,
  onSaveAndDiff,
}: DiffViewProps) {
  const [viewMode, setViewMode] = useState<DiffViewMode>('yaml')
  return (
    <section className="panel route-diff-panel">
      <div className="panel-head">
        <div>
          <h2>Diff</h2>
          <span>
            {isEnglish
              ? 'Compare this route draft with its published version.'
              : '对比当前路由草稿与已发布版本。'}
          </span>
        </div>
        <div className="route-diff-head-actions">
          <fieldset
            className="filters filter-fieldset"
            aria-label={isEnglish ? 'Diff view mode' : 'Diff 视图模式'}
          >
            <button
              type="button"
              className={`filter${viewMode === 'yaml' ? ' active' : ''}`}
              onClick={() => setViewMode('yaml')}
            >
              YAML Diff
            </button>
            <button
              type="button"
              className={`filter${viewMode === 'fields' ? ' active' : ''}`}
              onClick={() => setViewMode('fields')}
            >
              {isEnglish ? 'Fields' : '字段对比'}
            </button>
          </fieldset>
          <button
            className="secondary"
            type="button"
            disabled={busy !== '' || needsSave}
            onClick={onRefresh}
          >
            <GitCompareArrows size={14} />
            {actionLabel(
              isEnglish,
              busy,
              'diff',
              translateText(isEnglish ? 'en-US' : 'zh-CN', '刷新 Diff'),
            )}
          </button>
        </div>
      </div>
      <RouteDiffContent
        isEnglish={isEnglish}
        diffData={diffData}
        viewMode={viewMode}
        needsSave={needsSave}
        busy={busy}
        onSaveAndDiff={onSaveAndDiff}
      />
    </section>
  )
}

function RouteHistoryView({
  isEnglish,
  entries,
  loading,
  canRollback,
  onRollback,
}: HistoryViewProps) {
  const historyContent = (() => {
    if (loading) {
      return (
        <div className="route-diff-empty">
          <div className="loading-skeleton" />
        </div>
      )
    }
    if (entries.length === 0) {
      return (
        <div className="route-diff-empty">
          <b>{isEnglish ? 'No published revisions yet' : '暂无已发布版本'}</b>
        </div>
      )
    }
    return (
      <RouteBindingHistoryList
        isEnglish={isEnglish}
        entries={entries}
        canRollback={canRollback}
        action="rollback"
        includeDeletedAction
        onAction={onRollback}
      />
    )
  })()

  return (
    <section className="panel route-diff-panel">
      <div className="panel-head">
        <div>
          <h2>{isEnglish ? 'Published history' : '发布历史'}</h2>
          <span>
            {isEnglish
              ? 'Immutable snapshots are recorded after each successful publish or delete.'
              : '每次成功发布或删除后都会记录不可变快照。'}
          </span>
        </div>
      </div>
      {historyContent}
      {!canRollback && (
        <small className="route-history-hint">
          {isEnglish
            ? 'Save or discard current edits before rollback.'
            : '请先保存或放弃当前编辑，再执行回滚。'}
        </small>
      )}
    </section>
  )
}

function RoutePreviewBody({
  isEnglish,
  activeTab,
  previewYaml,
  routeYaml,
  yamlError,
  onChangeYaml,
}: Pick<
  PreviewViewProps,
  'isEnglish' | 'activeTab' | 'previewYaml' | 'routeYaml' | 'yamlError' | 'onChangeYaml'
>) {
  if (activeTab === 'yaml') {
    return (
      <>
        <textarea
          className="route-preview-code route-yaml-editor"
          value={routeYaml}
          spellCheck={false}
          aria-label={isEnglish ? 'Editable route YAML' : '可编辑路由 YAML'}
          aria-invalid={Boolean(yamlError)}
          aria-describedby={yamlError ? 'route-yaml-error' : undefined}
          onChange={(event) => onChangeYaml(event.target.value)}
        />
        {yamlError && (
          <div className="route-yaml-error" id="route-yaml-error" role="alert">
            <AlertCircle size={15} />
            <span>{isEnglish ? `YAML error: ${yamlError}` : `YAML 错误：${yamlError}`}</span>
          </div>
        )}
      </>
    )
  }
  if (previewYaml) return <pre className="route-preview-code">{previewYaml}</pre>
  return (
    <div className="route-preview-empty">
      <FileCode2 size={22} />
      <b>{isEnglish ? 'Preview is not generated' : '还没有生成预览'}</b>
      <span>
        {isEnglish
          ? 'Generate a preview to inspect the compiled gateway runtime configuration.'
          : '生成预览后查看编译后的网关运行时配置（只读）。'}
      </span>
    </div>
  )
}

type PreviewActionProps = Pick<
  PreviewViewProps,
  'isEnglish' | 'activeTab' | 'busy' | 'yamlError' | 'onApplyYaml' | 'onPreview'
>

function RoutePreviewAction({
  isEnglish,
  activeTab,
  busy,
  yamlError,
  onApplyYaml,
  onPreview,
}: PreviewActionProps) {
  if (activeTab === 'yaml') {
    return (
      <button
        className="secondary"
        type="button"
        disabled={busy !== '' || Boolean(yamlError)}
        onClick={onApplyYaml}
      >
        <CheckCircle2 size={14} />
        {isEnglish ? 'Sync to form' : '同步到表单'}
      </button>
    )
  }
  return (
    <button className="secondary" type="button" disabled={busy !== ''} onClick={onPreview}>
      <Eye size={14} />
      {actionLabel(isEnglish, busy, 'preview', isEnglish ? 'Generate preview' : '生成预览')}
    </button>
  )
}

type PreviewMetaProps = Pick<
  PreviewViewProps,
  'isEnglish' | 'activeTab' | 'yamlError' | 'yamlDefaultsApplied'
>

function RoutePreviewMeta({
  isEnglish,
  activeTab,
  yamlError,
  yamlDefaultsApplied,
}: PreviewMetaProps) {
  const isYaml = activeTab === 'yaml'
  return (
    <div className="route-preview-meta">
      <FileCode2 size={15} />
      <span>{isYaml ? 'route-binding.yaml' : 'api_config.yaml'}</span>
      {isYaml ? (
        <span className={`route-yaml-sync ${yamlSyncClass(yamlError)}`}>
          {yamlSyncLabel(isEnglish, yamlError, yamlDefaultsApplied)}
        </span>
      ) : (
        <span className="muted">{isEnglish ? 'Read only' : '只读'}</span>
      )}
    </div>
  )
}

function RoutePreviewView({
  isEnglish,
  activeTab,
  busy,
  previewYaml,
  routeYaml,
  yamlError,
  yamlDefaultsApplied,
  onApplyYaml,
  onChangeYaml,
  onPreview,
}: PreviewViewProps) {
  return (
    <section className="panel route-preview-panel">
      <div className="panel-head">
        <div>
          <h2>{previewTitle(isEnglish, activeTab)}</h2>
          <span>{previewDescription(isEnglish, activeTab)}</span>
        </div>
        <RoutePreviewAction
          isEnglish={isEnglish}
          activeTab={activeTab}
          busy={busy}
          yamlError={yamlError}
          onApplyYaml={onApplyYaml}
          onPreview={onPreview}
        />
      </div>
      <RoutePreviewMeta
        isEnglish={isEnglish}
        activeTab={activeTab}
        yamlError={yamlError}
        yamlDefaultsApplied={yamlDefaultsApplied}
      />
      <RoutePreviewBody
        isEnglish={isEnglish}
        activeTab={activeTab}
        previewYaml={previewYaml}
        routeYaml={routeYaml}
        yamlError={yamlError}
        onChangeYaml={onChangeYaml}
      />
    </section>
  )
}

export function RouteEditorContent({
  isEnglish,
  loading,
  activeTab,
  mode,
  object,
  busy,
  diffData,
  needsSaveForDiff,
  previewYaml,
  routeYaml,
  yamlError,
  yamlDefaultsApplied,
  options,
  issueMessage,
  onNameChange,
  onEntryChange,
  onTargetChange,
  onParamAdd,
  onParamUpdate,
  onParamRemove,
  onEnabledChange,
  onRequestDelete,
  onRefreshDiff,
  onSaveAndDiff,
  onApplyYaml,
  onChangeYaml,
  onPreview,
  historyEntries,
  historyLoading,
  canRollback,
  onRollback,
}: ContentProps) {
  if (loading) {
    return (
      <div
        className="route-binding-loading"
        aria-label={isEnglish ? 'Loading route' : '正在加载路由'}
      >
        <div className="loading-skeleton" />
        <div className="loading-skeleton" />
      </div>
    )
  }
  if (activeTab === 'form') {
    return (
      <RouteFormView
        isEnglish={isEnglish}
        mode={mode}
        entry={object.spec.entry}
        name={object.metadata.name}
        target={{
          application: object.spec.serviceSelection.application,
          interface: object.spec.serviceSelection.interface,
          method: object.spec.invocation.method,
          version: object.spec.serviceSelection.version,
          group: object.spec.serviceSelection.group,
          timeout: object.spec.invocation.timeout,
        }}
        params={object.spec.invocation.parameters}
        enabled={object.spec.enabled}
        busy={busy}
        issueMessage={issueMessage}
        entryProtocols={options?.entryProtocols || []}
        httpMethods={options?.httpMethods || []}
        paramTypes={options?.paramTypes || []}
        onNameChange={onNameChange}
        onPathChange={(value) => onEntryChange('path', value)}
        onMethodChange={(value) => onEntryChange('method', value)}
        onChange={onTargetChange}
        onAdd={onParamAdd}
        onUpdate={onParamUpdate}
        onRemove={onParamRemove}
        onEnabledChange={onEnabledChange}
        onRequestDelete={onRequestDelete}
      />
    )
  }
  if (activeTab === 'diff') {
    return (
      <RouteDiffView
        isEnglish={isEnglish}
        diffData={diffData}
        needsSave={needsSaveForDiff}
        busy={busy}
        onRefresh={onRefreshDiff}
        onSaveAndDiff={onSaveAndDiff}
      />
    )
  }
  if (activeTab === 'history') {
    return (
      <RouteHistoryView
        isEnglish={isEnglish}
        entries={historyEntries}
        loading={historyLoading}
        canRollback={canRollback}
        onRollback={onRollback}
      />
    )
  }
  return (
    <RoutePreviewView
      isEnglish={isEnglish}
      activeTab={activeTab}
      busy={busy}
      previewYaml={previewYaml}
      routeYaml={routeYaml}
      yamlError={yamlError}
      yamlDefaultsApplied={yamlDefaultsApplied}
      onApplyYaml={onApplyYaml}
      onChangeYaml={onChangeYaml}
      onPreview={() => onPreview()}
    />
  )
}

export function formatDiffValue(value: unknown) {
  if (value === null || value === undefined) return '∅'
  if (typeof value === 'string') return value
  if (typeof value === 'bigint') return `${value}n`
  if (typeof value === 'function') return `[Function ${value.name || 'anonymous'}]`
  if (typeof value === 'symbol') return value.toString()
  try {
    const formatted = JSON.stringify(value, null, 2)
    if (formatted !== undefined) return formatted
  } catch {
    return '<unserializable value>'
  }
  return '<unserializable value>'
}
