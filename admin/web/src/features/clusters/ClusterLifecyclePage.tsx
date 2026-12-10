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
import type { Dispatch, SetStateAction } from 'react'
import {
  AlertCircle,
  AlertTriangle,
  ArrowLeft,
  Boxes,
  CheckCircle2,
  Copy,
  Eye,
  FileCode2,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  SlidersHorizontal,
  Trash2,
  Upload,
} from 'lucide-react'
import { ConfirmDialog, PageHeader, useToast } from '../../components/ui'
import { pickText, type Locale } from '../../i18n'
import { clusterApi } from '../../services/cluster-api'
import { clusterLifecycleApi } from '../../services/cluster-lifecycle-api'
import type {
  AdminClusterObject,
  ClusterDiff,
  ClusterDraft,
  ClusterFieldSchema,
  ClusterHistory,
  ClusterSchema,
  ClusterStatus,
} from '../../services/cluster-lifecycle-api'
import { ApiError } from '../../services/http'
import type { JsonObject } from '../../types/api'
import {
  clusterFieldValue,
  emptyCluster,
  parseClusterYaml,
  stringifyClusterYaml,
  updateClusterField,
} from './ClusterEditorModel'

type EditorState = { draft: ClusterDraft | null; object: AdminClusterObject; dirty: boolean }
type ConfirmAction = { kind: 'back' | 'draft' | 'runtime' | 'rollback'; revision?: number }
type ClusterFilter = 'all' | 'published' | 'draft'
type StatusBadgeTone = 'published' | 'draft' | 'disabled'

type ClusterPageProps = Readonly<{
  locale: Locale
  onDirtyChange?: (dirty: boolean) => void
}>

type ClusterListRow = Readonly<{
  key: string
  name: string
  type: string
  endpoint: string
  statusTone: StatusBadgeTone
  statusLabel: string
  filterBucket: 'published' | 'draft'
  draft?: ClusterDraft
  runtimeItem?: JsonObject
}>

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

function formatDiffValue(value: unknown): string {
  if (value === null || value === undefined) return '∅'
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  try {
    return JSON.stringify(value)
  } catch {
    return '∅'
  }
}

function formatRuntimeField(value: unknown, fallback: string): string {
  if (typeof value === 'string') return value || fallback
  if (typeof value === 'number') return value ? String(value) : fallback
  if (typeof value === 'boolean') return String(value)
  return fallback
}

function displayError(error: unknown) {
  if (error instanceof Error) return error.message
  return typeof error === 'string' ? error : formatDiffValue(error)
}

function clusterID(value: JsonObject) {
  const id = Number(value.id)
  return Number.isInteger(id) && id > 0 ? id : 0
}

function draftStatusBadge(
  draft: ClusterDraft,
  publishedIDs: Set<number>,
  locale: Locale,
): { tone: StatusBadgeTone; label: string; bucket: 'published' | 'draft' } {
  if (!draft.sourceId) {
    return {
      tone: 'draft',
      label: pickText(locale, '草稿', 'Draft'),
      bucket: 'draft',
    }
  }
  if (publishedIDs.has(draft.sourceId)) {
    return {
      tone: 'published',
      label: pickText(locale, '已发布 / 草稿', 'Published / draft'),
      bucket: 'published',
    }
  }
  return {
    tone: 'disabled',
    label: pickText(locale, '已删除 / 草稿', 'Published missing / draft'),
    bucket: 'draft',
  }
}

function buildClusterListRows(
  drafts: ClusterDraft[],
  runtime: JsonObject[],
  locale: Locale,
): ClusterListRow[] {
  const publishedIDs = new Set(runtime.map(clusterID))
  const linked = new Set(drafts.map((draft) => draft.sourceId).filter(Boolean))
  const draftRows: ClusterListRow[] = drafts.map((draft) => {
    const badge = draftStatusBadge(draft, publishedIDs, locale)
    return {
      key: draft.id,
      name: draft.object.metadata.name || pickText(locale, '未命名草稿', 'Unnamed draft'),
      type: draft.object.spec?.type || '—',
      endpoint: `${draft.object.spec?.endpoint?.address || '—'}:${draft.object.spec?.endpoint?.port || '—'}`,
      statusTone: badge.tone,
      statusLabel: badge.label,
      filterBucket: badge.bucket,
      draft,
    }
  })
  const runtimeRows: ClusterListRow[] = runtime
    .filter((item) => !linked.has(clusterID(item)))
    .map((item) => ({
      key: `runtime-${clusterID(item)}`,
      name: formatRuntimeField(item.name, pickText(locale, '未命名集群', 'Unnamed cluster')),
      type: formatRuntimeField(item.type, '—'),
      endpoint: `${formatRuntimeField(item.address, '—')}:${formatRuntimeField(item.port, '—')}`,
      statusTone: 'published',
      statusLabel: pickText(locale, '已发布', 'Published'),
      filterBucket: 'published',
      runtimeItem: item,
    }))
  return [...draftRows, ...runtimeRows]
}

function filterClusterRows(
  rows: ClusterListRow[],
  filter: ClusterFilter,
  query: string,
): ClusterListRow[] {
  const keyword = query.trim().toLowerCase()
  return rows.filter((row) => {
    if (filter !== 'all' && row.filterBucket !== filter) return false
    if (!keyword) return true
    return `${row.name} ${row.type} ${row.endpoint}`.toLowerCase().includes(keyword)
  })
}

function editorStatusBadge(
  sourceMissing: boolean,
  publishedExists: boolean,
  locale: Locale,
): { tone: StatusBadgeTone; label: string } {
  if (sourceMissing) {
    return {
      tone: 'disabled',
      label: pickText(
        locale,
        '原集群已删除 · 草稿保留',
        'Original cluster deleted · draft retained',
      ),
    }
  }
  if (publishedExists) {
    return {
      tone: 'published',
      label: pickText(locale, '已发布 · 可继续编辑草稿', 'Published · draft can be edited'),
    }
  }
  return {
    tone: 'draft',
    label: pickText(locale, '草稿尚未发布', 'Draft is not published'),
  }
}

function confirmDialogCopy(confirm: ConfirmAction | null, locale: Locale) {
  switch (confirm?.kind) {
    case 'back':
      return {
        title: pickText(locale, '放弃未保存改动？', 'Discard unsaved changes?'),
        description: pickText(
          locale,
          '返回列表后，当前尚未保存的草稿改动将会丢失。',
          'Returning to the list will discard your unsaved draft changes.',
        ),
        confirmLabel: pickText(locale, '放弃并返回', 'Discard'),
        tone: 'danger' as const,
      }
    case 'rollback':
      return {
        title: pickText(locale, '恢复并发布此版本？', 'Restore and publish this revision?'),
        description: pickText(
          locale,
          '将使用选定历史版本的配置覆盖草稿并发布到运行时网关。',
          'The selected historical revision will overwrite the draft and publish to the gateway.',
        ),
        confirmLabel: pickText(locale, '恢复并发布', 'Restore and publish'),
        tone: 'primary' as const,
      }
    case 'runtime':
      return {
        title: pickText(locale, '删除已发布集群？', 'Delete published cluster?'),
        description: pickText(
          locale,
          '运行时集群将被移除，当前草稿会保留以便后续恢复或另存。',
          'The runtime cluster will be removed while the current draft remains available.',
        ),
        confirmLabel: pickText(locale, '确认删除', 'Delete'),
        tone: 'danger' as const,
      }
    default:
      return {
        title: pickText(locale, '删除草稿？', 'Delete draft?'),
        description: pickText(locale, '已发布配置会保留。', 'Published configuration will remain.'),
        confirmLabel: pickText(locale, '确认删除', 'Delete'),
        tone: 'danger' as const,
      }
  }
}

function filterLabel(filter: ClusterFilter, locale: Locale) {
  switch (filter) {
    case 'published':
      return pickText(locale, '已发布', 'Published')
    case 'draft':
      return pickText(locale, '仅草稿', 'Draft')
    default:
      return pickText(locale, '全部', 'All')
  }
}

function ensureEditableObject(
  editor: EditorState | null,
  yamlError: string,
  emptyMessage: string,
): AdminClusterObject {
  if (!editor || yamlError) {
    throw new Error(yamlError || emptyMessage)
  }
  return editor.object
}

async function performConfirmedClusterAction(
  action: ConfirmAction,
  draft: ClusterDraft,
  locale: Locale,
  callbacks: Readonly<{
    closeEditor: () => void
    refreshDraft: (target: ClusterDraft) => Promise<void>
    reloadList: () => Promise<void>
    notifySuccess: (message: string) => void
  }>,
) {
  if (action.kind === 'draft') {
    await clusterLifecycleApi.removeDraft(draft)
    callbacks.closeEditor()
    await callbacks.reloadList()
    callbacks.notifySuccess(pickText(locale, '草稿已删除', 'Draft deleted'))
    return
  }
  if (action.kind === 'runtime' && draft.sourceId) {
    await clusterApi.remove(String(draft.sourceId))
    await callbacks.refreshDraft(draft)
    await callbacks.reloadList()
    callbacks.notifySuccess(
      pickText(locale, '已发布集群已删除，草稿仍保留', 'Published cluster deleted; draft remains'),
    )
    return
  }
  if (action.kind === 'rollback' && action.revision) {
    await clusterLifecycleApi.rollback(draft, action.revision)
    await callbacks.refreshDraft(draft)
    await callbacks.reloadList()
    callbacks.notifySuccess(
      pickText(locale, '历史版本已恢复并发布', 'Historical revision restored and published'),
    )
  }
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

function ClusterEditorHeader({
  locale,
  current,
  status,
  sourceMissing,
  historyCount,
  busy,
  yamlError,
  errorNotice,
  onBack,
  onValidate,
  onPreview,
  onSave,
  onPublish,
  onCopyAsNewDraft,
}: Readonly<{
  locale: Locale
  current: EditorState
  status: ClusterStatus | null
  sourceMissing: boolean
  historyCount: number
  busy: string
  yamlError: string
  errorNotice: string
  onBack: () => void
  onValidate: () => void
  onPreview: () => void
  onSave: () => void
  onPublish: () => void
  onCopyAsNewDraft: () => void
}>) {
  const statusInfo = editorStatusBadge(sourceMissing, Boolean(status?.publishedExists), locale)
  const publishDisabled =
    Boolean(busy) ||
    !current.draft ||
    status?.id !== current.draft.id ||
    sourceMissing ||
    current.dirty ||
    Boolean(yamlError)

  return (
    <>
      <div className="route-editor-backbar">
        <button type="button" className="route-editor-back" onClick={onBack}>
          <ArrowLeft size={15} aria-hidden="true" />
          {pickText(locale, '返回集群列表', 'Back to clusters')}
        </button>
        <div className="route-editor-revisions">
          {current.draft ? (
            <span className="route-revision draft">
              {pickText(locale, '草稿', 'Draft')} #{current.draft.revision}
            </span>
          ) : (
            <span className="route-revision draft">{pickText(locale, '新草稿', 'New draft')}</span>
          )}
          {status?.publishedExists && (
            <span className="route-revision published">
              {pickText(locale, '已发布', 'Published')} #{status.publishedRevision}
            </span>
          )}
        </div>
      </div>

      <div className="route-editor-titlebar">
        <div>
          <h1>
            {current.object.metadata.name || pickText(locale, '未命名集群', 'Unnamed cluster')}
          </h1>
          <div className="route-editor-summary">
            <span className={`badge ${statusInfo.tone}`}>
              <i />
              {statusInfo.label}
            </span>
            {current.dirty && (
              <span className="badge draft">
                <i />
                {pickText(locale, '有未保存改动', 'Unsaved changes')}
              </span>
            )}
            {current.draft && (
              <span className="cluster-editor-id">ID {current.draft.id.slice(0, 8)}</span>
            )}
          </div>
        </div>
        <div className="route-editor-actions">
          <button type="button" className="secondary" disabled={Boolean(busy)} onClick={onValidate}>
            <CheckCircle2 size={14} aria-hidden="true" />
            {pickText(locale, '校验', 'Validate')}
          </button>
          <button type="button" className="secondary" disabled={Boolean(busy)} onClick={onPreview}>
            <Eye size={14} aria-hidden="true" />
            {pickText(locale, '预览', 'Preview')}
          </button>
          <button type="button" className="secondary" disabled={Boolean(busy)} onClick={onSave}>
            <Save size={14} aria-hidden="true" />
            {busy === 'save'
              ? pickText(locale, '保存中…', 'Saving…')
              : pickText(locale, '保存草稿', 'Save draft')}
          </button>
          <button type="button" className="primary" disabled={publishDisabled} onClick={onPublish}>
            <Upload size={14} aria-hidden="true" />
            {busy === 'publish'
              ? pickText(locale, '发布中…', 'Publishing…')
              : pickText(locale, '发布', 'Publish')}
          </button>
        </div>
      </div>

      {sourceMissing && (
        <output className="alert-banner warning cluster-recovery">
          <div className="cluster-recovery-copy">
            <AlertTriangle size={16} aria-hidden="true" />
            <p>
              {historyCount > 0
                ? pickText(
                    locale,
                    '原集群已删除，无法直接发布此草稿。可从发布历史恢复，或将当前配置复制为新草稿。',
                    'The original cluster was deleted. Restore a published revision, or copy this configuration to a new draft.',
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

function ClusterDiffContent({
  locale,
  dirty,
  diff,
}: Readonly<{
  locale: Locale
  dirty: boolean
  diff: ClusterDiff | null
}>) {
  if (dirty) {
    return (
      <p className="muted">
        {pickText(locale, '保存草稿后刷新差异。', 'Save the draft to refresh the diff.')}
      </p>
    )
  }
  if (!diff?.changes.length) {
    return <p className="muted">{pickText(locale, '暂无差异', 'No changes')}</p>
  }
  return (
    <ul className="cluster-diff">
      {diff.changes.map((change) => (
        <li key={change.path}>
          <code>{change.path}</code>
          <span>
            {formatDiffValue(change.before)} → {formatDiffValue(change.after)}
          </span>
        </li>
      ))}
    </ul>
  )
}

function ClusterInspector({
  locale,
  preview,
  dirty,
  diff,
}: Readonly<{
  locale: Locale
  preview: string
  dirty: boolean
  diff: ClusterDiff | null
}>) {
  return (
    <div className="cluster-inspector">
      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>{pickText(locale, '运行时预览', 'Runtime preview')}</h2>
            <span>
              {pickText(
                locale,
                '即将发布到网关运行时的编译结果',
                'Compiled YAML ready to be published to the gateway runtime',
              )}
            </span>
          </div>
        </div>
        {preview ? (
          <pre>{preview}</pre>
        ) : (
          <p className="muted">
            {pickText(
              locale,
              '点击预览生成即将发布的 YAML。',
              'Preview the YAML that will be published.',
            )}
          </p>
        )}
      </section>

      <section className="panel">
        <div className="panel-head">
          <div>
            <h2>{pickText(locale, '草稿与已发布差异', 'Draft and published diff')}</h2>
            <span>
              {pickText(
                locale,
                '对比已保存草稿与当前运行时集群配置',
                'Changes between the saved draft and the published cluster',
              )}
            </span>
          </div>
        </div>
        <ClusterDiffContent locale={locale} dirty={dirty} diff={diff} />
      </section>
    </div>
  )
}

function ClusterHistoryCard({
  locale,
  history,
  busy,
  dirty,
  hasUnsavedChanges,
  onRefresh,
  onRequestRollback,
}: Readonly<{
  locale: Locale
  history: ClusterHistory[]
  busy: string
  dirty: boolean
  hasUnsavedChanges: boolean
  onRefresh: () => void
  onRequestRollback: (revision: number) => void
}>) {
  return (
    <section className="panel cluster-history">
      <div className="panel-head">
        <div>
          <h2>{pickText(locale, '发布历史', 'Published history')}</h2>
          <span>
            {pickText(
              locale,
              '可随时将集群配置回滚至任意已发布版本',
              'Restore and republish any previously published revision',
            )}
          </span>
        </div>
        <button
          type="button"
          className="secondary"
          disabled={Boolean(busy) || hasUnsavedChanges}
          onClick={onRefresh}
        >
          <RefreshCw size={14} aria-hidden="true" />
          {pickText(locale, '刷新', 'Refresh')}
        </button>
      </div>
      {history.length > 0 ? (
        <ul className="cluster-history-list">
          {history.map((entry) => (
            <li key={entry.revision}>
              <span className="cluster-history-meta">
                <strong className="cluster-history-rev">#{entry.revision}</strong>
                <span>{new Date(entry.publishedAt).toLocaleString(locale)}</span>
                <span>·</span>
                <span>{entry.object.metadata.name}</span>
              </span>
              <button
                type="button"
                className="link-btn"
                disabled={Boolean(busy) || dirty}
                onClick={() => onRequestRollback(entry.revision)}
              >
                <RotateCcw size={13} aria-hidden="true" />
                {pickText(locale, '恢复并发布', 'Restore and publish')}
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted">
          {pickText(locale, '还没有发布历史。', 'No published revisions yet.')}
        </p>
      )}
    </section>
  )
}

function ClusterEditorWorkspace({
  locale,
  editor,
  schema,
  status,
  diff,
  history,
  mode,
  yamlText,
  yamlError,
  issues,
  preview,
  errorNotice,
  busy,
  hasUnsavedChanges,
  sourceMissing,
  onSelectMode,
  onChangeField,
  onChangeYaml,
  onBack,
  onValidate,
  onPreview,
  onSave,
  onPublish,
  onCopyAsNewDraft,
  onRefreshHistory,
  onRequestConfirm,
}: Readonly<{
  locale: Locale
  editor: EditorState
  schema: ClusterSchema | null
  status: ClusterStatus | null
  diff: ClusterDiff | null
  history: ClusterHistory[]
  mode: 'form' | 'yaml'
  yamlText: string
  yamlError: string
  issues: Array<{ path: string; message: string }>
  preview: string
  errorNotice: string
  busy: string
  hasUnsavedChanges: boolean
  sourceMissing: boolean
  onSelectMode: (nextMode: 'form' | 'yaml') => void
  onChangeField: (path: string, value: string) => void
  onChangeYaml: (value: string) => void
  onBack: () => void
  onValidate: () => void
  onPreview: () => void
  onSave: () => void
  onPublish: () => void
  onCopyAsNewDraft: () => void
  onRefreshHistory: () => void
  onRequestConfirm: (action: ConfirmAction) => void
}>) {
  return (
    <div className="cluster-editor">
      <ClusterEditorHeader
        locale={locale}
        current={editor}
        status={status}
        sourceMissing={sourceMissing}
        historyCount={history.length}
        busy={busy}
        yamlError={yamlError}
        errorNotice={errorNotice}
        onBack={onBack}
        onValidate={onValidate}
        onPreview={onPreview}
        onSave={onSave}
        onPublish={onPublish}
        onCopyAsNewDraft={onCopyAsNewDraft}
      />

      <div
        className="route-editor-tabs"
        role="tablist"
        aria-label={pickText(locale, '编辑模式', 'Edit mode')}
      >
        <button
          type="button"
          role="tab"
          aria-selected={mode === 'form'}
          className={mode === 'form' ? 'active' : ''}
          onClick={() => onSelectMode('form')}
        >
          <SlidersHorizontal size={14} aria-hidden="true" />
          {pickText(locale, '结构化表单', 'Form')}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={mode === 'yaml'}
          className={mode === 'yaml' ? 'active' : ''}
          onClick={() => onSelectMode('yaml')}
        >
          <FileCode2 size={14} aria-hidden="true" />
          {pickText(locale, '高级 YAML', 'Advanced YAML')}
        </button>
      </div>

      {mode === 'form' ? (
        <form
          className="panel cluster-form"
          noValidate
          onSubmit={(event) => {
            event.preventDefault()
            onSave()
          }}
        >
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
        </form>
      ) : (
        <div className="panel cluster-yaml-panel">
          <label htmlFor="cluster-yaml">
            {pickText(locale, '旧版 Cluster YAML', 'Legacy Cluster YAML')}
          </label>
          <p className="muted">
            {pickText(
              locale,
              '运行时 ID 由系统管理；可粘贴旧版 YAML。',
              'Runtime ID is managed by Pixiu; you can paste legacy YAML.',
            )}
          </p>
          <textarea
            id="cluster-yaml"
            className="resize-none"
            spellCheck={false}
            value={yamlText}
            onChange={(event) => onChangeYaml(event.target.value)}
            aria-invalid={Boolean(yamlError)}
            aria-describedby={yamlError ? 'cluster-yaml-error' : undefined}
          />
          {yamlError && (
            <p id="cluster-yaml-error" className="route-field-error" role="alert">
              {yamlError}
            </p>
          )}
        </div>
      )}

      <ClusterInspector locale={locale} preview={preview} dirty={editor.dirty} diff={diff} />

      {editor.draft && (
        <>
          <ClusterHistoryCard
            locale={locale}
            history={history}
            busy={busy}
            dirty={editor.dirty}
            hasUnsavedChanges={hasUnsavedChanges}
            onRefresh={onRefreshHistory}
            onRequestRollback={(revision) => onRequestConfirm({ kind: 'rollback', revision })}
          />
          <div className="cluster-danger-actions">
            <button
              type="button"
              className="link-btn danger-link"
              disabled={Boolean(busy)}
              onClick={() => onRequestConfirm({ kind: 'draft' })}
            >
              <Trash2 size={14} aria-hidden="true" />
              {pickText(locale, '删除草稿', 'Delete draft')}
            </button>
            {status?.publishedExists && (
              <button
                type="button"
                className="link-btn danger-link"
                disabled={Boolean(busy)}
                onClick={() => onRequestConfirm({ kind: 'runtime' })}
              >
                <Trash2 size={14} aria-hidden="true" />
                {pickText(locale, '删除已发布集群', 'Delete published cluster')}
              </button>
            )}
          </div>
        </>
      )}
    </div>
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

  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>{pickText(locale, '名称', 'Name')}</th>
            <th>{pickText(locale, '类型', 'Type')}</th>
            <th>{pickText(locale, '端点', 'Endpoint')}</th>
            <th>{pickText(locale, '状态', 'Status')}</th>
            <th>{pickText(locale, '操作', 'Actions')}</th>
          </tr>
        </thead>
        <tbody>
          {filtered.map((row) => (
            <tr key={row.key}>
              <td>
                <b>{row.name}</b>
              </td>
              <td>
                <span className="mono">{row.type}</span>
              </td>
              <td>
                <span className="mono">{row.endpoint}</span>
              </td>
              <td>
                <span className={`badge ${row.statusTone}`}>
                  <i />
                  {row.statusLabel}
                </span>
              </td>
              <td>
                <button
                  type="button"
                  className="link-btn"
                  disabled={Boolean(busy)}
                  onClick={() => {
                    if (row.draft) onOpenDraft(row.draft)
                    else if (row.runtimeItem) onOpenPublished(row.runtimeItem)
                  }}
                >
                  {pickText(locale, '编辑', 'Edit')}
                </button>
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

function ClusterListView({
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
          '编辑集群草稿、校验并预览配置，再发布到网关运行时。',
          'Edit cluster drafts, validate and preview configuration, then publish to the gateway.',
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

function parseYamlEditResult(
  value: string,
  editor: EditorState,
): { editor: EditorState; yamlError: string; clearIssues: boolean } {
  try {
    const object = parseClusterYaml(value, editor.draft?.sourceId)
    return {
      editor: { ...editor, object, dirty: true },
      yamlError: '',
      clearIssues: true,
    }
  } catch (error) {
    return {
      editor: { ...editor, dirty: true },
      yamlError: displayError(error),
      clearIssues: false,
    }
  }
}

async function saveOrCreateClusterDraft(
  editor: EditorState | null,
  yamlError: string,
  locale: Locale,
) {
  const object = ensureEditableObject(
    editor,
    yamlError,
    pickText(locale, '没有可保存的配置', 'No configuration to save'),
  )
  return editor?.draft
    ? clusterLifecycleApi.update(editor.draft, object)
    : clusterLifecycleApi.create(object)
}

async function publishValidatedClusterDraft(
  editor: EditorState | null,
  yamlError: string,
  sourceMissing: boolean,
  locale: Locale,
) {
  if (!editor?.draft || editor.dirty || yamlError) {
    throw new Error(
      pickText(locale, '请先保存有效草稿，再发布', 'Save a valid draft before publishing'),
    )
  }
  if (sourceMissing) {
    throw new Error(
      pickText(
        locale,
        '原集群已删除。请恢复历史版本，或复制为新草稿后发布。',
        'The original cluster was deleted. Restore a revision or copy this configuration to a new draft.',
      ),
    )
  }
  await clusterLifecycleApi.publish(editor.draft)
  return editor.draft
}

async function createDraftFromPublishedCluster(item: JsonObject, locale: Locale) {
  const id = clusterID(item)
  if (!id) throw new Error(pickText(locale, '集群缺少有效 ID', 'Cluster has no valid ID'))
  return clusterLifecycleApi.fromPublished(id)
}

function useBeforeUnloadGuard(active: boolean) {
  useEffect(() => {
    if (!active) return
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault()
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [active])
}

function useClusterListData() {
  const [runtime, setRuntime] = useState<JsonObject[]>([])
  const [drafts, setDrafts] = useState<ClusterDraft[]>([])
  const [schema, setSchema] = useState<ClusterSchema | null>(null)
  const [loading, setLoading] = useState(true)
  const [pageError, setPageError] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    setPageError('')
    try {
      const [published, saved, definition] = await Promise.all([
        clusterApi.list(),
        clusterLifecycleApi.listDrafts(),
        clusterLifecycleApi.schema(),
      ])
      setRuntime(published)
      setDrafts(saved)
      setSchema(definition)
    } catch (error) {
      setPageError(displayError(error))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  return { runtime, drafts, schema, loading, pageError, load }
}

function useClusterActionRunner(notifyError: (message: string) => void) {
  const [busy, setBusy] = useState('')
  const [errorNotice, setErrorNotice] = useState('')
  const [issues, setIssues] = useState<Array<{ path: string; message: string }>>([])

  const run = async (action: string, work: () => Promise<void>) => {
    if (busy) return
    setBusy(action)
    setErrorNotice('')
    try {
      await work()
    } catch (error) {
      if (error instanceof ApiError) setIssues(error.issues)
      const message = displayError(error)
      setErrorNotice(message)
      notifyError(message)
      window.setTimeout(
        () => document.querySelector<HTMLElement>('.cluster-editor [aria-invalid="true"]')?.focus(),
        0,
      )
    } finally {
      setBusy('')
    }
  }

  return { busy, errorNotice, setErrorNotice, issues, setIssues, run }
}

function useClusterEditorSession(
  setIssues: Dispatch<SetStateAction<Array<{ path: string; message: string }>>>,
  setErrorNotice: (message: string) => void,
) {
  const [editor, setEditor] = useState<EditorState | null>(null)
  const [status, setStatus] = useState<ClusterStatus | null>(null)
  const [diff, setDiff] = useState<ClusterDiff | null>(null)
  const [history, setHistory] = useState<ClusterHistory[]>([])
  const [mode, setMode] = useState<'form' | 'yaml'>('form')
  const [yamlText, setYamlText] = useState('')
  const [yamlError, setYamlError] = useState('')
  const [preview, setPreview] = useState('')

  const openEditor = useCallback(
    (draft: ClusterDraft | null, object: AdminClusterObject) => {
      setEditor({ draft, object, dirty: false })
      setMode('form')
      setYamlText(stringifyClusterYaml(object))
      setYamlError('')
      setIssues([])
      setPreview('')
      setErrorNotice('')
      setStatus(null)
      setDiff(null)
      setHistory([])
    },
    [setErrorNotice, setIssues],
  )

  const refreshEditor = useCallback(
    async (draft: ClusterDraft) => {
      const [fresh, publication, changes, revisions] = await Promise.all([
        clusterLifecycleApi.detail(draft.id),
        clusterLifecycleApi.status(draft.id),
        clusterLifecycleApi.diff(draft.id),
        clusterLifecycleApi.history(draft.id),
      ])
      setEditor({ draft: fresh, object: fresh.object, dirty: false })
      setYamlText(stringifyClusterYaml(fresh.object))
      setStatus(publication)
      setDiff(changes)
      setHistory(revisions)
      setIssues([])
      setYamlError('')
      setPreview('')
    },
    [setIssues],
  )

  const selectMode = (nextMode: 'form' | 'yaml') => {
    if (nextMode === 'form' && yamlError) return
    if (nextMode === 'yaml' && editor && mode === 'form') {
      setYamlText(stringifyClusterYaml(editor.object))
    }
    setMode(nextMode)
  }

  const changeField = (path: string, value: string) => {
    if (!editor) return
    const object = updateClusterField(editor.object, path, value)
    setEditor({ ...editor, object, dirty: true })
    setYamlText(stringifyClusterYaml(object))
    setIssues((current) => current.filter((issue) => issue.path !== path))
    setErrorNotice('')
    setPreview('')
  }

  const changeYaml = (value: string) => {
    setYamlText(value)
    setPreview('')
    setErrorNotice('')
    if (!editor) return
    const next = parseYamlEditResult(value, editor)
    setEditor(next.editor)
    setYamlError(next.yamlError)
    if (next.clearIssues) setIssues([])
  }

  const closeEditor = useCallback(() => setEditor(null), [])

  return {
    editor,
    status,
    diff,
    history,
    mode,
    yamlText,
    yamlError,
    preview,
    setPreview,
    openEditor,
    refreshEditor,
    closeEditor,
    selectMode,
    changeField,
    changeYaml,
  }
}

export function ClusterLifecyclePage({ locale, onDirtyChange }: ClusterPageProps) {
  const toast = useToast()
  const { runtime, drafts, schema, loading, pageError, load } = useClusterListData()
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<ClusterFilter>('all')
  const [confirm, setConfirm] = useState<ConfirmAction | null>(null)
  const { busy, errorNotice, setErrorNotice, issues, setIssues, run } = useClusterActionRunner(
    toast.error,
  )
  const session = useClusterEditorSession(setIssues, setErrorNotice)
  const { editor, status, yamlError } = session

  const hasUnsavedChanges = Boolean(editor?.dirty || yamlError)
  const sourceMissing = Boolean(
    editor?.draft?.sourceId && status?.id === editor.draft.id && !status.publishedExists,
  )

  useEffect(() => {
    onDirtyChange?.(hasUnsavedChanges)
  }, [hasUnsavedChanges, onDirtyChange])

  useEffect(() => () => onDirtyChange?.(false), [onDirtyChange])
  useBeforeUnloadGuard(hasUnsavedChanges)

  const rows = useMemo(
    () => buildClusterListRows(drafts, runtime, locale),
    [drafts, locale, runtime],
  )
  const filteredRows = useMemo(() => filterClusterRows(rows, filter, query), [filter, query, rows])

  const openDraft = (draft: ClusterDraft) =>
    void run('open', async () => {
      session.openEditor(draft, draft.object)
      await session.refreshEditor(draft)
    })

  const openPublished = (item: JsonObject) =>
    void run('open', async () => {
      const draft = await createDraftFromPublishedCluster(item, locale)
      session.openEditor(draft, draft.object)
      await session.refreshEditor(draft)
      await load()
    })

  const save = () =>
    void run('save', async () => {
      const saved = await saveOrCreateClusterDraft(editor, yamlError, locale)
      await session.refreshEditor(saved)
      await load()
      toast.success(pickText(locale, '草稿已保存', 'Draft saved'))
    })

  const validate = () =>
    void run('validate', async () => {
      const object = ensureEditableObject(
        editor,
        yamlError,
        pickText(locale, '请先检查 YAML', 'Check YAML first'),
      )
      setIssues([])
      await clusterLifecycleApi.validate(object, editor?.draft?.id)
      toast.success(pickText(locale, '校验通过', 'Validation passed'))
    })

  const showPreview = () =>
    void run('preview', async () => {
      const object = ensureEditableObject(
        editor,
        yamlError,
        pickText(locale, '请先检查 YAML', 'Check YAML first'),
      )
      setIssues([])
      const result = await clusterLifecycleApi.preview(object, editor?.draft?.id)
      session.setPreview(result.yaml)
      toast.success(pickText(locale, '已生成运行时 YAML 预览', 'Runtime YAML preview ready'))
    })

  const publish = () =>
    void run('publish', async () => {
      setIssues([])
      const draft = await publishValidatedClusterDraft(editor, yamlError, sourceMissing, locale)
      await session.refreshEditor(draft)
      await load()
      toast.success(
        pickText(
          locale,
          '集群已发布，正在通过 xDS 生效',
          'Cluster published; xDS propagation is in progress',
        ),
      )
    })

  const copyAsNewDraft = () =>
    void run('copy', async () => {
      const object = ensureEditableObject(
        editor,
        yamlError,
        pickText(locale, '没有可复制的配置', 'No configuration to copy'),
      )
      const copied = await clusterLifecycleApi.create(object)
      session.openEditor(copied, copied.object)
      await session.refreshEditor(copied)
      await load()
      toast.success(
        pickText(
          locale,
          '已复制为新草稿，原草稿仍保留',
          'Copied to a new draft; the original draft remains',
        ),
      )
    })

  const confirmed = () => {
    const action = confirm
    setConfirm(null)
    if (!action) return
    if (action.kind === 'back') {
      session.closeEditor()
      return
    }
    const currentDraft = editor?.draft
    if (!currentDraft) return
    void run(action.kind, () =>
      performConfirmedClusterAction(action, currentDraft, locale, {
        closeEditor: session.closeEditor,
        refreshDraft: session.refreshEditor,
        reloadList: load,
        notifySuccess: toast.success,
      }),
    )
  }

  const back = () => {
    if (hasUnsavedChanges) setConfirm({ kind: 'back' })
    else session.closeEditor()
  }

  const refreshHistory = () =>
    void run('refresh', async () => {
      if (editor?.draft) await session.refreshEditor(editor.draft)
    })

  const dialogCopy = confirmDialogCopy(confirm, locale)

  return (
    <div className="page-resource cluster-lifecycle">
      {editor ? (
        <ClusterEditorWorkspace
          locale={locale}
          editor={editor}
          schema={schema}
          status={status}
          diff={session.diff}
          history={session.history}
          mode={session.mode}
          yamlText={session.yamlText}
          yamlError={yamlError}
          issues={issues}
          preview={session.preview}
          errorNotice={errorNotice}
          busy={busy}
          hasUnsavedChanges={hasUnsavedChanges}
          sourceMissing={sourceMissing}
          onSelectMode={session.selectMode}
          onChangeField={session.changeField}
          onChangeYaml={session.changeYaml}
          onBack={back}
          onValidate={validate}
          onPreview={showPreview}
          onSave={save}
          onPublish={publish}
          onCopyAsNewDraft={copyAsNewDraft}
          onRefreshHistory={refreshHistory}
          onRequestConfirm={setConfirm}
        />
      ) : (
        <ClusterListView
          locale={locale}
          loading={loading}
          pageError={pageError}
          rows={rows}
          filteredRows={filteredRows}
          query={query}
          filter={filter}
          busy={busy}
          canCreate={!loading && Boolean(schema)}
          onQueryChange={setQuery}
          onFilterChange={setFilter}
          onReload={() => void load()}
          onCreate={() => session.openEditor(null, emptyCluster(schema?.fields.type?.default))}
          onOpenDraft={openDraft}
          onOpenPublished={openPublished}
        />
      )}

      <ConfirmDialog
        open={Boolean(confirm)}
        locale={locale}
        title={dialogCopy.title}
        description={dialogCopy.description}
        confirmLabel={dialogCopy.confirmLabel}
        cancelLabel={pickText(locale, '取消', 'Cancel')}
        tone={dialogCopy.tone}
        busy={Boolean(busy)}
        onConfirm={confirmed}
        onCancel={() => setConfirm(null)}
      />
    </div>
  )
}
