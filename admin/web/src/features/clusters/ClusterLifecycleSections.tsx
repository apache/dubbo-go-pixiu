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

import { useMemo, useState } from 'react'
import {
  AlertCircle,
  AlertTriangle,
  ArrowLeft,
  Boxes,
  CheckCircle2,
  Copy,
  Eye,
  FileCode2,
  GitCompareArrows,
  History,
  Info,
  Plus,
  RefreshCw,
  Save,
  Search,
  Send,
  Server,
  Trash2,
} from 'lucide-react'
import { PageHeader } from '../../components/ui'
import { pickText, type Locale } from '../../i18n'
import type {
  AdminClusterObject,
  ClusterDiff,
  ClusterDraft,
  ClusterFieldSchema,
  ClusterHistory,
  ClusterSchema,
  ClusterStatus,
} from '../../services/cluster-lifecycle-api'
import type { JsonObject } from '../../types/api'
import { classifyDiffChange, type DiffChangeKind } from '../config/routeDisplay'
import { YamlDiffView } from '../config/YamlDiffView'
import { clusterFieldValue, stringifyClusterYaml } from './ClusterEditorModel'
import { ClusterHistoryList } from './ClusterHistoryList'
import {
  clusterEndpointSummary,
  describeClusterDiffPath,
  formatClusterDiffValue,
} from './clusterDisplay'

export type ClusterEditorTab = 'form' | 'diff' | 'history' | 'preview' | 'yaml'
export type ClusterFilter = 'all' | 'published' | 'draft'
export type ClusterStatusTone = 'published' | 'draft' | 'disabled'
export type ClusterEditorState = {
  draft: ClusterDraft | null
  object: AdminClusterObject
  dirty: boolean
}
export type ClusterConfirmAction = {
  kind: 'back' | 'draft' | 'runtime' | 'rollback'
  revision?: number
}

export type ClusterListRow = Readonly<{
  key: string
  name: string
  subKey: string
  type: string
  endpoint: string
  statusTone: ClusterStatusTone
  statusLabel: string
  secondaryTag?: string
  filterBucket: 'published' | 'draft'
  draft?: ClusterDraft
  runtimeItem?: JsonObject
}>

type DiffViewMode = 'yaml' | 'fields'

function fieldDefinition(
  schema: ClusterSchema | null,
  path: string,
): ClusterFieldSchema | undefined {
  switch (path) {
    case 'spec.type':
      return schema?.fields.type
    case 'spec.endpoint.address':
      return schema?.fields.endpoint?.properties?.address
    case 'spec.endpoint.port':
      return schema?.fields.endpoint?.properties?.port
    default:
      return undefined
  }
}

function diffKindLabel(kind: DiffChangeKind, isEnglish: boolean): string {
  if (kind === 'added') return isEnglish ? 'Added' : '新增'
  if (kind === 'removed') return isEnglish ? 'Removed' : '移除'
  return isEnglish ? 'Updated' : '修改'
}

function filterLabel(filter: ClusterFilter, locale: Locale): string {
  if (filter === 'published') return pickText(locale, '已发布', 'Published')
  if (filter === 'draft') return pickText(locale, '仅草稿', 'Draft')
  return pickText(locale, '全部', 'All')
}

function editorPublishState(
  sourceMissing: boolean,
  publishedExists: boolean,
  dirty: boolean,
  locale: Locale,
): { stateClass: 'published' | 'draft'; text: string } {
  if (sourceMissing) {
    return {
      stateClass: 'draft',
      text: pickText(locale, '原集群已删除', 'Published missing'),
    }
  }
  if (dirty) {
    return {
      stateClass: 'draft',
      text: pickText(locale, '未保存草稿', 'Unsaved edits'),
    }
  }
  if (publishedExists) {
    return {
      stateClass: 'published',
      text: pickText(locale, '已发布', 'Published'),
    }
  }
  return {
    stateClass: 'draft',
    text: pickText(locale, '仅草稿', 'Draft only'),
  }
}

export function ClusterEditorHeader({
  locale,
  current,
  status,
  sourceMissing,
  historyCount,
  busy,
  hasUnsavedChanges,
  yamlError,
  errorNotice,
  onBack,
  onRefresh,
  onValidate,
  onSave,
  onPublish,
  onCopyAsNewDraft,
}: Readonly<{
  locale: Locale
  current: ClusterEditorState
  status: ClusterStatus | null
  sourceMissing: boolean
  historyCount: number
  busy: string
  hasUnsavedChanges: boolean
  yamlError: string
  errorNotice: string
  onBack: () => void
  onRefresh: () => void
  onValidate: () => void
  onSave: () => void
  onPublish: () => void
  onCopyAsNewDraft: () => void
}>) {
  const publishState = editorPublishState(
    sourceMissing,
    Boolean(status?.publishedExists),
    current.dirty,
    locale,
  )
  const publishDisabled =
    Boolean(busy) ||
    !current.draft ||
    status?.id !== current.draft.id ||
    sourceMissing ||
    current.dirty ||
    Boolean(yamlError)
  const typeLabel = current.object.spec?.type || pickText(locale, '未选类型', 'Unset')
  const endpointText = clusterEndpointSummary(current.object)

  return (
    <>
      <div className="route-editor-backbar">
        <button type="button" className="route-editor-back" onClick={onBack}>
          <ArrowLeft size={15} aria-hidden="true" />
          {pickText(locale, '返回集群列表', 'Back to clusters')}
        </button>
        <div
          className="route-editor-revisions"
          aria-label={pickText(locale, '集群版本', 'Cluster revisions')}
        >
          {current.draft && (
            <button
              type="button"
              className="secondary route-copy-link"
              disabled={Boolean(busy) || hasUnsavedChanges}
              onClick={onRefresh}
            >
              <RefreshCw size={13} aria-hidden="true" />
              {pickText(locale, '刷新', 'Refresh')}
            </button>
          )}
          <span className="route-revision draft">
            {pickText(locale, '草稿 rev', 'Draft rev')} {current.draft?.revision || '-'}
          </span>
          <span className="route-revision published">
            {pickText(locale, '已发布 rev', 'Published rev')}{' '}
            {status?.publishedExists ? status.publishedRevision : '-'}
          </span>
        </div>
      </div>

      <div className="route-editor-titlebar">
        <div>
          <h1>
            {current.object.metadata.name || pickText(locale, '未命名集群', 'Unnamed cluster')}
          </h1>
          <div className="route-editor-summary">
            <span className="method get">{typeLabel}</span>
            <span className="route-editor-path">{endpointText}</span>
            <span className={`route-editor-state ${publishState.stateClass}`}>
              <i /> {publishState.text}
            </span>
            {current.draft && (
              <span className={`route-editor-lifecycle ${sourceMissing ? 'disabled' : 'enabled'}`}>
                <i />
                {sourceMissing
                  ? pickText(locale, '草稿保留', 'Draft retained')
                  : `ID ${current.draft.id.slice(0, 8)}`}
              </span>
            )}
          </div>
        </div>
        <div className="route-editor-actions">
          <button
            type="button"
            className="secondary"
            disabled={Boolean(busy) || Boolean(yamlError)}
            onClick={onValidate}
          >
            <CheckCircle2 size={14} aria-hidden="true" />
            {busy === 'validate'
              ? pickText(locale, '校验中…', 'Checking…')
              : pickText(locale, '校验', 'Validate')}
          </button>
          <button
            type="button"
            className="secondary"
            disabled={Boolean(busy) || Boolean(yamlError)}
            onClick={onSave}
          >
            <Save size={14} aria-hidden="true" />
            {busy === 'save'
              ? pickText(locale, '保存中…', 'Saving…')
              : pickText(locale, '保存草稿', 'Save draft')}
          </button>
          <button type="button" className="primary" disabled={publishDisabled} onClick={onPublish}>
            <Send size={14} aria-hidden="true" />
            {busy === 'publish'
              ? pickText(locale, '发布中…', 'Publishing…')
              : pickText(locale, '发布', 'Publish')}
          </button>
        </div>
      </div>

      <details className="route-editor-contract-details">
        <summary>
          <Info size={14} aria-hidden="true" />
          <span className="route-contract-mark">
            {pickText(locale, '原子发布说明', 'ATOMIC PUBLISH')}
          </span>
          <span className="route-contract-summary-hint">
            {pickText(
              locale,
              '保存仅更新草稿；发布将按单个集群原子写入网关并通过 xDS 生效（点击展开详情）。',
              'Save updates draft only; Publish commits this cluster atomically via xDS.',
            )}
          </span>
        </summary>
        <p>
          {pickText(
            locale,
            '保存只更新当前集群草稿，不会影响线上流量。发布会以稳定的运行时 ID 原子写入 etcd，并触发 xDS 增量推送；已被已发布监听器引用的集群不可改名或删除。',
            'Saving updates the cluster draft without changing live traffic. Publishing atomically writes to etcd with a stable runtime ID and triggers xDS propagation; clusters referenced by a published Listener cannot be renamed or deleted.',
          )}
        </p>
      </details>

      {sourceMissing && (
        <output className="alert-banner warning cluster-recovery">
          <div className="cluster-recovery-copy">
            <AlertTriangle size={16} aria-hidden="true" />
            <p>
              {historyCount > 0
                ? pickText(
                    locale,
                    '原集群已删除，无法直接发布此草稿。可在「历史」页签恢复已发布版本，或将当前配置复制为新草稿。',
                    'The original cluster was deleted. Restore a published revision in History, or copy this configuration to a new draft.',
                  )
                : pickText(
                    locale,
                    '原集群已删除，无法直接发布此草稿。将当前配置复制为新草稿后即可继续发布。',
                    'The original cluster was deleted. Copy this configuration to a new draft to publish it.',
                  )}
            </p>
          </div>
          <button
            type="button"
            className="secondary"
            disabled={Boolean(busy) || Boolean(yamlError)}
            onClick={onCopyAsNewDraft}
          >
            <Copy size={14} aria-hidden="true" />
            {busy === 'copy'
              ? pickText(locale, '正在复制…', 'Copying…')
              : pickText(locale, '复制为新草稿', 'Copy to new draft')}
          </button>
        </output>
      )}

      {errorNotice && (
        <div className="alert-banner error" role="alert">
          <AlertCircle size={16} aria-hidden="true" />
          <span>{errorNotice}</span>
        </div>
      )}
    </>
  )
}

export function ClusterEditorTabs({
  locale,
  activeTab,
  diffCount,
  historyCount,
  yamlError,
  onChange,
}: Readonly<{
  locale: Locale
  activeTab: ClusterEditorTab
  diffCount: number
  historyCount: number
  yamlError: string
  onChange: (tab: ClusterEditorTab) => void
}>) {
  return (
    <div
      className="route-editor-tabs"
      role="tablist"
      aria-label={pickText(locale, '集群编辑视图', 'Cluster editor views')}
    >
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'form'}
        className={activeTab === 'form' ? 'active' : ''}
        disabled={Boolean(yamlError) && activeTab === 'yaml'}
        onClick={() => onChange('form')}
      >
        {pickText(locale, '表单', 'Form')}
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'diff'}
        className={activeTab === 'diff' ? 'active' : ''}
        disabled={Boolean(yamlError) && activeTab === 'yaml'}
        onClick={() => onChange('diff')}
      >
        <GitCompareArrows size={14} aria-hidden="true" /> Diff
        {diffCount > 0 && <em className="tab-count">{diffCount}</em>}
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'history'}
        className={activeTab === 'history' ? 'active' : ''}
        onClick={() => onChange('history')}
      >
        <History size={14} aria-hidden="true" /> {pickText(locale, '历史', 'History')}
        {historyCount > 0 && <em className="tab-count">{historyCount}</em>}
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'preview'}
        className={activeTab === 'preview' ? 'active' : ''}
        disabled={Boolean(yamlError) && activeTab === 'yaml'}
        onClick={() => onChange('preview')}
      >
        <Eye size={14} aria-hidden="true" /> {pickText(locale, '预览', 'Preview')}
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'yaml'}
        className={activeTab === 'yaml' ? 'active' : ''}
        onClick={() => onChange('yaml')}
      >
        <FileCode2 size={14} aria-hidden="true" /> YAML
      </button>
    </div>
  )
}

function ClusterFormField({
  locale,
  schema,
  object,
  issues,
  path,
  title,
  hint,
  kind = 'text',
  onChange,
}: Readonly<{
  locale: Locale
  schema: ClusterSchema | null
  object: AdminClusterObject
  issues: Array<{ path: string; message: string }>
  path: string
  title: string
  hint: string
  kind?: 'text' | 'number' | 'select'
  onChange: (path: string, value: string) => void
}>) {
  const definition = fieldDefinition(schema, path)
  const error = issues.find((issue) => issue.path === path)?.message
  const id = `cluster-${path.split('.').join('-')}`
  const value = clusterFieldValue(object, path)
  const choices = definition?.enum ?? []

  return (
    <div className="cluster-field">
      <label htmlFor={id}>
        {title}
        {definition?.required ? ' *' : ''}
      </label>
      {kind === 'select' ? (
        <select
          id={id}
          value={value}
          onChange={(event) => onChange(path, event.target.value)}
          aria-invalid={Boolean(error)}
          aria-describedby={error ? `${id}-error` : `${id}-hint`}
        >
          <option value="">{pickText(locale, '请选择', 'Select a type')}</option>
          {value && !choices.includes(value) && <option value={value}>{value}</option>}
          {choices.map((option) => (
            <option key={option} value={option}>
              {option}
            </option>
          ))}
        </select>
      ) : (
        <input
          id={id}
          type={kind}
          value={value}
          placeholder={definition?.ui?.placeholder ?? hint}
          min={kind === 'number' ? definition?.minimum : undefined}
          max={kind === 'number' ? definition?.maximum : undefined}
          step={kind === 'number' ? 1 : undefined}
          onChange={(event) => onChange(path, event.target.value)}
          aria-invalid={Boolean(error)}
          aria-describedby={error ? `${id}-error` : `${id}-hint`}
        />
      )}
      {error ? (
        <small id={`${id}-error`} className="route-field-error">
          {error}
        </small>
      ) : (
        <small id={`${id}-hint`}>{hint}</small>
      )}
    </div>
  )
}

export function ClusterFormView({
  locale,
  editor,
  schema,
  status,
  issues,
  busy,
  onChangeField,
  onSave,
  onRequestConfirm,
}: Readonly<{
  locale: Locale
  editor: ClusterEditorState
  schema: ClusterSchema | null
  status: ClusterStatus | null
  issues: Array<{ path: string; message: string }>
  busy: string
  onChangeField: (path: string, value: string) => void
  onSave: () => void
  onRequestConfirm: (action: ClusterConfirmAction) => void
}>) {
  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        onSave()
      }}
    >
      <div className="route-editor-layout">
        <section className="panel route-editor-card">
          <div className="panel-head">
            <div>
              <h2>{pickText(locale, '身份与发现', 'Identity and discovery')}</h2>
              <span>
                {pickText(
                  locale,
                  '定义集群唯一标识与后端服务发现模式。',
                  'Define the cluster name and upstream discovery mode.',
                )}
              </span>
            </div>
          </div>
          <div className="cluster-form-stack">
            <ClusterFormField
              locale={locale}
              schema={schema}
              object={editor.object}
              issues={issues}
              path="metadata.name"
              title={pickText(locale, '集群名称', 'Cluster name')}
              hint={pickText(locale, '例如 user-provider', 'For example user-provider')}
              onChange={onChangeField}
            />
            <ClusterFormField
              locale={locale}
              schema={schema}
              object={editor.object}
              issues={issues}
              path="spec.type"
              title={pickText(locale, '发现类型', 'Discovery type')}
              hint={pickText(locale, '选择运行时支持的类型', 'Choose a supported discovery type')}
              kind="select"
              onChange={onChangeField}
            />
          </div>
        </section>

        <section className="panel route-editor-card">
          <div className="panel-head">
            <div>
              <h2>{pickText(locale, '后端端点', 'Backend endpoint')}</h2>
              <span>
                {pickText(
                  locale,
                  '配置上游服务实例地址与监听端口。',
                  'Configure the upstream service host address and port.',
                )}
              </span>
            </div>
          </div>
          <div className="cluster-form-stack">
            <ClusterFormField
              locale={locale}
              schema={schema}
              object={editor.object}
              issues={issues}
              path="spec.endpoint.address"
              title={pickText(locale, '端点地址', 'Endpoint address')}
              hint="127.0.0.1"
              onChange={onChangeField}
            />
            <ClusterFormField
              locale={locale}
              schema={schema}
              object={editor.object}
              issues={issues}
              path="spec.endpoint.port"
              title={pickText(locale, '端点端口', 'Endpoint port')}
              hint="20880"
              kind="number"
              onChange={onChangeField}
            />
          </div>
        </section>
      </div>

      {editor.draft && (
        <section className="panel danger-zone-panel">
          <div className="panel-head">
            <div>
              <h2>{pickText(locale, '危险操作', 'Danger zone')}</h2>
              <span>
                {editor.draft.sourceId
                  ? pickText(
                      locale,
                      `当前关联运行时集群 ID ${editor.draft.sourceId}，请按需选择删除草稿或下线运行时集群。`,
                      `Linked to runtime cluster ID ${editor.draft.sourceId}. Choose whether to remove the draft or the live runtime cluster.`,
                    )
                  : pickText(
                      locale,
                      '针对当前集群草稿的删除操作，请确认影响范围后再执行。',
                      'Destructive actions for this cluster draft. Confirm the impact before continuing.',
                    )}
              </span>
            </div>
          </div>
          <div className="danger-zone-list">
            <div className="danger-zone-row">
              <div className="danger-zone-copy">
                <strong>{pickText(locale, '删除草稿', 'Delete draft')}</strong>
                <small>
                  {pickText(
                    locale,
                    '仅移除当前草稿，不影响线上已发布集群。',
                    'Removes this draft only; any published cluster remains active.',
                  )}
                </small>
              </div>
              <button
                type="button"
                className="secondary danger-outline-btn"
                disabled={Boolean(busy)}
                onClick={() => onRequestConfirm({ kind: 'draft' })}
              >
                <Trash2 size={14} aria-hidden="true" />
                {pickText(locale, '删除草稿', 'Delete draft')}
              </button>
            </div>
            {status?.publishedExists && (
              <div className="danger-zone-row">
                <div className="danger-zone-copy">
                  <strong>{pickText(locale, '删除已发布集群', 'Delete published cluster')}</strong>
                  <small>
                    {pickText(
                      locale,
                      '从网关运行时下线并移除集群，当前草稿与发布历史仍会保留。',
                      'Removes the cluster from gateway runtime while keeping this draft and publish history.',
                    )}
                  </small>
                </div>
                <button
                  type="button"
                  className="secondary danger-outline-btn"
                  disabled={Boolean(busy)}
                  onClick={() => onRequestConfirm({ kind: 'runtime' })}
                >
                  <Trash2 size={14} aria-hidden="true" />
                  {pickText(locale, '删除已发布集群', 'Delete published cluster')}
                </button>
              </div>
            )}
          </div>
        </section>
      )}
    </form>
  )
}

function ClusterDiffSummaryBar({
  isEnglish,
  diff,
}: Readonly<{
  isEnglish: boolean
  diff: ClusterDiff
}>) {
  const counts = diff.changes.reduce(
    (acc, change) => {
      acc[classifyDiffChange(change)] += 1
      return acc
    },
    { added: 0, modified: 0, removed: 0 },
  )
  const firstPublish = !diff.published
  return (
    <div className="route-diff-summary">
      <strong>
        {isEnglish
          ? `${diff.changes.length} field change(s)`
          : `共 ${diff.changes.length} 项配置变更`}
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

function ClusterDiffBody({
  locale,
  diff,
  viewMode,
  needsSave,
  busy,
  onSaveAndDiff,
}: Readonly<{
  locale: Locale
  diff: ClusterDiff | null
  viewMode: DiffViewMode
  needsSave: boolean
  busy: string
  onSaveAndDiff: () => void
}>) {
  const isEnglish = locale === 'en-US'
  if (needsSave) {
    return (
      <div className="route-diff-empty">
        <Save size={22} aria-hidden="true" />
        <b>
          {pickText(
            locale,
            '当前表单有未保存改动',
            'Save draft to compare against the published version',
          )}
        </b>
        <span>
          {pickText(
            locale,
            '保存草稿后即可对比草稿与当前已发布集群之间的逐项差异。',
            'Diff compares the saved draft in etcd with the currently published cluster.',
          )}
        </span>
        <button type="button" className="primary" disabled={Boolean(busy)} onClick={onSaveAndDiff}>
          <Save size={14} aria-hidden="true" />
          {busy === 'save'
            ? pickText(locale, '保存中…', 'Saving…')
            : pickText(locale, '保存草稿并对比', 'Save draft & compare')}
        </button>
      </div>
    )
  }
  if (!diff || diff.changes.length === 0) {
    return (
      <div className="route-diff-empty">
        <CheckCircle2 size={22} aria-hidden="true" />
        <b>{pickText(locale, '当前集群没有未发布改动', 'No unpublished changes')}</b>
        <span>
          {pickText(
            locale,
            '草稿版本与已发布版本内容一致。',
            'The saved draft and published cluster are identical.',
          )}
        </span>
      </div>
    )
  }

  const beforeYaml = diff.published ? stringifyClusterYaml(diff.published) : ''
  const afterYaml = stringifyClusterYaml(diff.draft.object)

  return (
    <>
      <ClusterDiffSummaryBar isEnglish={isEnglish} diff={diff} />
      {viewMode === 'yaml' ? (
        <div className="route-diff-yaml-wrap">
          <YamlDiffView
            beforeYaml={beforeYaml}
            afterYaml={afterYaml}
            isEnglish={isEnglish}
            filename="cluster.yaml"
          />
        </div>
      ) : (
        <div className="route-diff-list">
          {diff.changes.map((change) => {
            const kind = classifyDiffChange(change)
            return (
              <div className="route-diff-row" key={change.path}>
                <div className="route-diff-field">
                  <div className="route-diff-field-head">
                    <strong>{describeClusterDiffPath(change.path, isEnglish)}</strong>
                    <span className={`diff-kind-tag ${kind}`}>
                      {diffKindLabel(kind, isEnglish)}
                    </span>
                  </div>
                  <code>{change.path}</code>
                </div>
                <div className="route-diff-value before">
                  <small>{isEnglish ? 'Published' : '已发布'}</small>
                  <pre>{formatClusterDiffValue(change.before)}</pre>
                </div>
                <div className="route-diff-value after">
                  <small>{isEnglish ? 'Draft' : '草稿'}</small>
                  <pre>{formatClusterDiffValue(change.after)}</pre>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </>
  )
}

export function ClusterDiffView({
  locale,
  diff,
  needsSave,
  busy,
  onRefresh,
  onSaveAndDiff,
}: Readonly<{
  locale: Locale
  diff: ClusterDiff | null
  needsSave: boolean
  busy: string
  onRefresh: () => void
  onSaveAndDiff: () => void
}>) {
  const [viewMode, setViewMode] = useState<DiffViewMode>('yaml')
  return (
    <section className="panel route-diff-panel">
      <div className="panel-head">
        <div>
          <h2>{pickText(locale, '草稿与已发布对比', 'Draft vs published')}</h2>
          <span>
            {pickText(
              locale,
              '展示已保存草稿与当前运行时集群之间的变更。',
              'Shows changes between the saved draft and the published cluster.',
            )}
          </span>
        </div>
        <div className="route-diff-head-actions">
          <fieldset
            className="filters filter-fieldset"
            aria-label={pickText(locale, '差异视图', 'Diff view')}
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
              {pickText(locale, '字段对比', 'Fields')}
            </button>
          </fieldset>
          <button
            type="button"
            className="secondary"
            disabled={Boolean(busy) || needsSave}
            onClick={onRefresh}
          >
            <GitCompareArrows size={14} aria-hidden="true" />
            {pickText(locale, '刷新 Diff', 'Refresh diff')}
          </button>
        </div>
      </div>
      <ClusterDiffBody
        locale={locale}
        diff={diff}
        viewMode={viewMode}
        needsSave={needsSave}
        busy={busy}
        onSaveAndDiff={onSaveAndDiff}
      />
    </section>
  )
}

export function ClusterHistoryView({
  locale,
  history,
  publishedExists,
  canRollback,
  busy,
  onRollback,
}: Readonly<{
  locale: Locale
  history: ClusterHistory[]
  publishedExists: boolean
  canRollback: boolean
  busy: boolean
  onRollback: (revision: number) => void
}>) {
  return (
    <section className="panel route-diff-panel">
      <div className="panel-head">
        <div>
          <h2>{pickText(locale, '发布历史', 'Published history')}</h2>
          <span>
            {pickText(
              locale,
              '每次成功发布都会记录不可变快照，可随时对比差异并恢复发布。',
              'Immutable snapshots are recorded after each publish and can be diffed or restored.',
            )}
          </span>
        </div>
      </div>
      {history.length === 0 ? (
        <div className="route-diff-empty">
          <b>{pickText(locale, '暂无已发布版本', 'No published revisions yet')}</b>
          <span>
            {pickText(
              locale,
              '首次发布此集群后，这里将按时间线展示每次发布变更。',
              'Publish this cluster to start tracking revision history.',
            )}
          </span>
        </div>
      ) : (
        <ClusterHistoryList
          locale={locale}
          entries={history}
          publishedExists={publishedExists}
          canRollback={canRollback}
          busy={busy}
          onRollback={onRollback}
        />
      )}
      {!canRollback && history.length > 0 && (
        <small className="route-history-hint">
          {pickText(
            locale,
            '请先保存或放弃当前编辑，再执行恢复发布。',
            'Save or discard current edits before restoring a revision.',
          )}
        </small>
      )}
    </section>
  )
}

function ClusterPreviewBody({
  locale,
  isYaml,
  previewYaml,
  yamlText,
  yamlError,
  onChangeYaml,
}: Readonly<{
  locale: Locale
  isYaml: boolean
  previewYaml: string
  yamlText: string
  yamlError: string
  onChangeYaml: (value: string) => void
}>) {
  if (isYaml) {
    return (
      <>
        <textarea
          id="cluster-yaml"
          className="route-preview-code route-yaml-editor"
          spellCheck={false}
          aria-label={pickText(locale, '可编辑集群 YAML', 'Editable cluster YAML')}
          aria-invalid={Boolean(yamlError)}
          aria-describedby={yamlError ? 'cluster-yaml-error' : undefined}
          value={yamlText}
          onChange={(event) => onChangeYaml(event.target.value)}
        />
        {yamlError && (
          <div className="route-yaml-error" id="cluster-yaml-error" role="alert">
            <AlertCircle size={15} aria-hidden="true" />
            <span>{yamlError}</span>
          </div>
        )}
      </>
    )
  }
  if (previewYaml) {
    return <pre className="route-preview-code">{previewYaml}</pre>
  }
  return (
    <div className="route-preview-empty">
      <FileCode2 size={22} aria-hidden="true" />
      <b>{pickText(locale, '还没有生成预览', 'Preview is not generated')}</b>
      <span>
        {pickText(
          locale,
          '点击右上角「生成预览」查看编译后的网关运行时集群配置。',
          'Generate a preview to inspect the compiled gateway cluster configuration.',
        )}
      </span>
    </div>
  )
}

export function ClusterPreviewView({
  locale,
  activeTab,
  busy,
  previewYaml,
  yamlText,
  yamlError,
  onChangeYaml,
  onSyncToForm,
  onGeneratePreview,
}: Readonly<{
  locale: Locale
  activeTab: 'preview' | 'yaml'
  busy: string
  previewYaml: string
  yamlText: string
  yamlError: string
  onChangeYaml: (value: string) => void
  onSyncToForm: () => void
  onGeneratePreview: () => void
}>) {
  const isYaml = activeTab === 'yaml'
  return (
    <section className="panel route-preview-panel">
      <div className="panel-head">
        <div>
          <h2>{isYaml ? 'YAML' : pickText(locale, '运行时预览', 'Runtime preview')}</h2>
          <span>
            {isYaml
              ? pickText(
                  locale,
                  '编辑 AdminCluster 或旧版 Cluster YAML，语法有效的改动会同步回表单。',
                  'Edit AdminCluster or legacy Cluster YAML. Valid changes sync back to the form.',
                )
              : pickText(
                  locale,
                  '由当前 AdminCluster 编译器生成的运行时 YAML（只读）。',
                  'Compiled runtime YAML generated by the AdminCluster compiler (read only).',
                )}
          </span>
        </div>
        {isYaml ? (
          <button
            type="button"
            className="secondary"
            disabled={Boolean(busy) || Boolean(yamlError)}
            onClick={onSyncToForm}
          >
            <CheckCircle2 size={14} aria-hidden="true" />
            {pickText(locale, '返回表单查看', 'View in form')}
          </button>
        ) : (
          <button
            type="button"
            className="secondary"
            disabled={Boolean(busy)}
            onClick={onGeneratePreview}
          >
            <Eye size={14} aria-hidden="true" />
            {busy === 'preview'
              ? pickText(locale, '生成中…', 'Generating…')
              : pickText(locale, '生成预览', 'Generate preview')}
          </button>
        )}
      </div>

      <div className="route-preview-meta">
        <FileCode2 size={15} aria-hidden="true" />
        <span>cluster.yaml</span>
        {isYaml ? (
          <span className={`route-yaml-sync ${yamlError ? 'error' : 'synced'}`}>
            {yamlError
              ? pickText(locale, 'YAML / Schema 错误', 'Invalid YAML / schema')
              : pickText(locale, '已与表单同步', 'Synced with form')}
          </span>
        ) : (
          <span className="muted">{pickText(locale, '只读', 'Read only')}</span>
        )}
      </div>

      <ClusterPreviewBody
        locale={locale}
        isYaml={isYaml}
        previewYaml={previewYaml}
        yamlText={yamlText}
        yamlError={yamlError}
        onChangeYaml={onChangeYaml}
      />
    </section>
  )
}

function ClusterListContent({
  locale,
  loading,
  pageError,
  rows,
  filtered,
  busy,
  canCreate,
  onRetry,
  onCreate,
  onOpenDraft,
  onOpenPublished,
}: Readonly<{
  locale: Locale
  loading: boolean
  pageError: string
  rows: ClusterListRow[]
  filtered: ClusterListRow[]
  busy: string
  canCreate: boolean
  onRetry: () => void
  onCreate: () => void
  onOpenDraft: (draft: ClusterDraft) => void
  onOpenPublished: (item: JsonObject) => void
}>) {
  if (loading) return <div className="loading-skeleton" />
  if (pageError) {
    return (
      <div className="empty error-state" role="alert">
        <AlertCircle size={26} aria-hidden="true" />
        <b>{pickText(locale, '数据加载失败', 'Unable to load clusters')}</b>
        <span>{pageError}</span>
        <button type="button" className="secondary" onClick={onRetry}>
          <RefreshCw size={14} aria-hidden="true" />
          {pickText(locale, '重试', 'Retry')}
        </button>
      </div>
    )
  }
  if (rows.length === 0) {
    return (
      <div className="empty">
        <Boxes size={27} aria-hidden="true" />
        <b>{pickText(locale, '暂无集群配置', 'No clusters yet')}</b>
        <span>
          {pickText(
            locale,
            '创建草稿并发布后，后端服务集群会通过 xDS 同步至网关。',
            'Create a draft to configure and publish backend clusters to the gateway.',
          )}
        </span>
        <button type="button" className="primary" onClick={onCreate} disabled={!canCreate}>
          <Plus size={15} aria-hidden="true" />
          {pickText(locale, '新建草稿', 'New draft')}
        </button>
      </div>
    )
  }

  const openRow = (row: ClusterListRow) => {
    if (row.draft) onOpenDraft(row.draft)
    else if (row.runtimeItem) onOpenPublished(row.runtimeItem)
  }

  return (
    <div className="table-wrap">
      <table className="route-table">
        <thead>
          <tr>
            <th>{pickText(locale, '名称', 'Name')}</th>
            <th>{pickText(locale, '类型', 'Type')}</th>
            <th>{pickText(locale, '端点', 'Endpoint')}</th>
            <th>{pickText(locale, '状态', 'Status')}</th>
            <th aria-label={pickText(locale, '操作', 'Actions')} />
          </tr>
        </thead>
        <tbody>
          {filtered.map((row) => (
            <tr key={row.key}>
              <td>
                <button
                  type="button"
                  className="route-entry-cell-btn"
                  disabled={Boolean(busy)}
                  onClick={() => openRow(row)}
                >
                  <b>{row.name}</b>
                  {row.subKey && <small className="route-sub-key">{row.subKey}</small>}
                </button>
              </td>
              <td>
                <span className="cluster-type-tag">{row.type}</span>
              </td>
              <td>
                <span className="cluster-endpoint-cell">
                  <Server size={14} aria-hidden="true" />
                  <span className="mono">{row.endpoint}</span>
                </span>
              </td>
              <td>
                <div className="route-status-stack">
                  <span className={`badge ${row.statusTone}`}>
                    <i />
                    {row.statusLabel}
                  </span>
                  {row.secondaryTag && (
                    <span className="badge draft">
                      <i />
                      {row.secondaryTag}
                    </span>
                  )}
                </div>
              </td>
              <td>
                <div className="row-actions route-row-actions">
                  <button
                    type="button"
                    className="link-btn"
                    disabled={Boolean(busy)}
                    onClick={() => openRow(row)}
                  >
                    {pickText(locale, '编辑', 'Edit')}
                  </button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {filtered.length === 0 && (
        <div className="empty compact-empty">
          {pickText(locale, '没有匹配的集群', 'No matching clusters')}
        </div>
      )}
    </div>
  )
}

export function ClusterListView({
  locale,
  loading,
  pageError,
  rows,
  filteredRows,
  query,
  filter,
  busy,
  canCreate,
  onQueryChange,
  onFilterChange,
  onReload,
  onCreate,
  onOpenDraft,
  onOpenPublished,
}: Readonly<{
  locale: Locale
  loading: boolean
  pageError: string
  rows: ClusterListRow[]
  filteredRows: ClusterListRow[]
  query: string
  filter: ClusterFilter
  busy: string
  canCreate: boolean
  onQueryChange: (value: string) => void
  onFilterChange: (value: ClusterFilter) => void
  onReload: () => void
  onCreate: () => void
  onOpenDraft: (draft: ClusterDraft) => void
  onOpenPublished: (item: JsonObject) => void
}>) {
  const counts = useMemo(
    () => ({
      all: rows.length,
      published: rows.filter((row) => row.filterBucket === 'published').length,
      draft: rows.filter((row) => row.filterBucket === 'draft').length,
    }),
    [rows],
  )

  return (
    <>
      <PageHeader
        title={pickText(locale, '集群', 'Clusters')}
        description={pickText(
          locale,
          '编辑集群草稿、对比差异并预览配置，再原子发布到网关运行时。',
          'Edit cluster drafts, review diffs and previews, then publish atomically to the gateway.',
        )}
        actions={
          <>
            <button type="button" className="secondary" disabled={loading} onClick={onReload}>
              <RefreshCw size={14} aria-hidden="true" />
              {pickText(locale, '刷新', 'Refresh')}
            </button>
            <button type="button" className="primary" onClick={onCreate} disabled={!canCreate}>
              <Plus size={15} aria-hidden="true" />
              {pickText(locale, '新建草稿', 'New draft')}
            </button>
          </>
        }
      />
      <div className="panel route-panel cluster-list">
        <div className="toolbar">
          <label className="search">
            <Search size={16} aria-hidden="true" />
            <input
              aria-label={pickText(locale, '搜索集群', 'Search clusters')}
              placeholder={pickText(
                locale,
                '搜索集群名称、类型或端点',
                'Search cluster name, type, or endpoint',
              )}
              value={query}
              onChange={(event) => onQueryChange(event.target.value)}
            />
          </label>
          <div className="filters">
            {(['all', 'published', 'draft'] as const).map((item) => (
              <button
                type="button"
                key={item}
                className={`filter ${filter === item ? 'active' : ''}`}
                onClick={() => onFilterChange(item)}
              >
                {filterLabel(item, locale)} <span>{counts[item]}</span>
              </button>
            ))}
          </div>
        </div>
        <ClusterListContent
          locale={locale}
          loading={loading}
          pageError={pageError}
          rows={rows}
          filtered={filteredRows}
          busy={busy}
          canCreate={canCreate}
          onRetry={onReload}
          onCreate={onCreate}
          onOpenDraft={onOpenDraft}
          onOpenPublished={onOpenPublished}
        />
      </div>
    </>
  )
}
