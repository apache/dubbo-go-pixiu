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
import { ConfirmDialog, useToast } from '../../components/ui'
import { pickText, type Locale } from '../../i18n'
import { clusterApi } from '../../services/cluster-api'
import { clusterLifecycleApi } from '../../services/cluster-lifecycle-api'
import type {
  AdminClusterObject,
  ClusterDiff,
  ClusterDraft,
  ClusterHistory,
  ClusterSchema,
  ClusterStatus,
} from '../../services/cluster-lifecycle-api'
import { ApiError } from '../../services/http'
import type { JsonObject } from '../../types/api'
import {
  emptyCluster,
  parseClusterYaml,
  stringifyClusterYaml,
  updateClusterField,
} from './ClusterEditorModel'
import {
  ClusterDiffView,
  ClusterEditorHeader,
  ClusterEditorTabs,
  ClusterFormView,
  ClusterHistoryView,
  ClusterListView,
  ClusterPreviewView,
  type ClusterConfirmAction,
  type ClusterEditorState,
  type ClusterEditorTab,
  type ClusterFilter,
  type ClusterListRow,
  type ClusterStatusTone,
} from './ClusterLifecycleSections'
import { formatClusterDiffValue, formatClusterRuntimeField } from './clusterDisplay'

type ClusterPageProps = Readonly<{
  locale: Locale
  onDirtyChange?: (dirty: boolean) => void
}>

function displayError(error: unknown) {
  if (error instanceof Error) return error.message
  return typeof error === 'string' ? error : formatClusterDiffValue(error)
}

function clusterID(value: JsonObject) {
  const id = Number(value.id)
  return Number.isInteger(id) && id > 0 ? id : 0
}

function draftStatusBadge(
  draft: ClusterDraft,
  publishedIDs: Set<number>,
  locale: Locale,
): {
  tone: ClusterStatusTone
  label: string
  secondaryTag?: string
  bucket: 'published' | 'draft'
} {
  if (!draft.sourceId) {
    return {
      tone: 'draft',
      label: pickText(locale, '仅草稿', 'Draft only'),
      bucket: 'draft',
    }
  }
  if (publishedIDs.has(draft.sourceId)) {
    return {
      tone: 'published',
      label: pickText(locale, '已发布', 'Published'),
      secondaryTag: pickText(locale, '有草稿', 'Draft'),
      bucket: 'published',
    }
  }
  return {
    tone: 'disabled',
    label: pickText(locale, '原集群已删除', 'Published missing'),
    secondaryTag: pickText(locale, '保留草稿', 'Draft'),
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
      subKey: draft.sourceId
        ? `${pickText(locale, '运行时 ID', 'Runtime ID')} ${draft.sourceId} · rev ${draft.revision}`
        : `ID ${draft.id.slice(0, 8)} · rev ${draft.revision}`,
      type: draft.object.spec?.type || '—',
      endpoint: `${draft.object.spec?.endpoint?.address || '—'}:${draft.object.spec?.endpoint?.port || '—'}`,
      statusTone: badge.tone,
      statusLabel: badge.label,
      secondaryTag: badge.secondaryTag,
      filterBucket: badge.bucket,
      draft,
    }
  })
  const runtimeRows: ClusterListRow[] = runtime
    .filter((item) => !linked.has(clusterID(item)))
    .map((item) => {
      const runtimeId = clusterID(item)
      return {
        key: `runtime-${runtimeId}`,
        name: formatClusterRuntimeField(
          item.name,
          pickText(locale, '未命名集群', 'Unnamed cluster'),
        ),
        subKey: runtimeId ? `${pickText(locale, '运行时 ID', 'Runtime ID')} ${runtimeId}` : '',
        type: formatClusterRuntimeField(item.type, '—'),
        endpoint: `${formatClusterRuntimeField(item.address, '—')}:${formatClusterRuntimeField(item.port, '—')}`,
        statusTone: 'published',
        statusLabel: pickText(locale, '已发布', 'Published'),
        filterBucket: 'published',
        runtimeItem: item,
      }
    })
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
    return `${row.name} ${row.subKey} ${row.type} ${row.endpoint}`.toLowerCase().includes(keyword)
  })
}

function confirmDialogCopy(confirm: ClusterConfirmAction | null, locale: Locale) {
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

function ensureEditableObject(
  editor: ClusterEditorState | null,
  yamlError: string,
  emptyMessage: string,
): AdminClusterObject {
  if (!editor || yamlError) {
    throw new Error(yamlError || emptyMessage)
  }
  return editor.object
}

function parseYamlEditResult(
  value: string,
  editor: ClusterEditorState,
): { editor: ClusterEditorState; yamlError: string; clearIssues: boolean } {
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
  editor: ClusterEditorState | null,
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
  editor: ClusterEditorState | null,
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

async function performConfirmedClusterAction(
  action: ClusterConfirmAction,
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
  const [editor, setEditor] = useState<ClusterEditorState | null>(null)
  const [activeTab, setActiveTab] = useState<ClusterEditorTab>('form')
  const [status, setStatus] = useState<ClusterStatus | null>(null)
  const [diff, setDiff] = useState<ClusterDiff | null>(null)
  const [history, setHistory] = useState<ClusterHistory[]>([])
  const [yamlText, setYamlText] = useState('')
  const [yamlError, setYamlError] = useState('')
  const [preview, setPreview] = useState('')

  const openEditor = useCallback(
    (draft: ClusterDraft | null, object: AdminClusterObject) => {
      setEditor({ draft, object, dirty: false })
      setActiveTab('form')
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
    activeTab,
    setActiveTab,
    status,
    diff,
    history,
    yamlText,
    setYamlText,
    yamlError,
    preview,
    setPreview,
    openEditor,
    refreshEditor,
    closeEditor,
    changeField,
    changeYaml,
  }
}

function ClusterEditorTabPanel({
  locale,
  activeTab,
  editor,
  schema,
  status,
  diff,
  history,
  issues,
  preview,
  yamlText,
  yamlError,
  busy,
  hasUnsavedChanges,
  onChangeField,
  onChangeYaml,
  onSave,
  onSaveAndDiff,
  onRefresh,
  onGeneratePreview,
  onSyncToForm,
  onRequestConfirm,
}: Readonly<{
  locale: Locale
  activeTab: ClusterEditorTab
  editor: ClusterEditorState
  schema: ClusterSchema | null
  status: ClusterStatus | null
  diff: ClusterDiff | null
  history: ClusterHistory[]
  issues: Array<{ path: string; message: string }>
  preview: string
  yamlText: string
  yamlError: string
  busy: string
  hasUnsavedChanges: boolean
  onChangeField: (path: string, value: string) => void
  onChangeYaml: (value: string) => void
  onSave: () => void
  onSaveAndDiff: () => void
  onRefresh: () => void
  onGeneratePreview: () => void
  onSyncToForm: () => void
  onRequestConfirm: (action: ClusterConfirmAction) => void
}>) {
  if (activeTab === 'form') {
    return (
      <ClusterFormView
        locale={locale}
        editor={editor}
        schema={schema}
        status={status}
        issues={issues}
        busy={busy}
        onChangeField={onChangeField}
        onSave={onSave}
        onRequestConfirm={onRequestConfirm}
      />
    )
  }
  if (activeTab === 'diff') {
    return (
      <ClusterDiffView
        locale={locale}
        diff={diff}
        needsSave={!editor.draft || hasUnsavedChanges}
        busy={busy}
        onRefresh={onRefresh}
        onSaveAndDiff={onSaveAndDiff}
      />
    )
  }
  if (activeTab === 'history') {
    return (
      <ClusterHistoryView
        locale={locale}
        history={history}
        publishedExists={Boolean(status?.publishedExists)}
        canRollback={!editor.dirty && !yamlError}
        busy={Boolean(busy)}
        onRollback={(revision) => onRequestConfirm({ kind: 'rollback', revision })}
      />
    )
  }
  return (
    <ClusterPreviewView
      locale={locale}
      activeTab={activeTab}
      busy={busy}
      previewYaml={preview}
      yamlText={yamlText}
      yamlError={yamlError}
      onChangeYaml={onChangeYaml}
      onSyncToForm={onSyncToForm}
      onGeneratePreview={onGeneratePreview}
    />
  )
}

function dispatchConfirmedClusterAction(
  action: ClusterConfirmAction | null,
  draft: ClusterDraft | null | undefined,
  locale: Locale,
  run: (action: string, work: () => Promise<void>) => Promise<void>,
  callbacks: Readonly<{
    closeEditor: () => void
    refreshDraft: (target: ClusterDraft) => Promise<void>
    reloadList: () => Promise<void>
    notifySuccess: (message: string) => void
  }>,
) {
  if (!action) return
  if (action.kind === 'back') {
    callbacks.closeEditor()
    return
  }
  if (!draft) return
  void run(action.kind, () => performConfirmedClusterAction(action, draft, locale, callbacks))
}

function useClusterEditorCommands(
  locale: Locale,
  session: ReturnType<typeof useClusterEditorSession>,
  runner: ReturnType<typeof useClusterActionRunner>,
  reloadList: () => Promise<void>,
  notifySuccess: (message: string) => void,
) {
  const { editor, status, yamlError } = session
  const { setIssues, run } = runner
  const sourceMissing = Boolean(
    editor?.draft?.sourceId && status?.id === editor.draft.id && !status.publishedExists,
  )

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
      await reloadList()
    })

  const save = () =>
    void run('save', async () => {
      const saved = await saveOrCreateClusterDraft(editor, yamlError, locale)
      await session.refreshEditor(saved)
      await reloadList()
      notifySuccess(pickText(locale, '草稿已保存', 'Draft saved'))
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
      notifySuccess(pickText(locale, '校验通过', 'Validation passed'))
    })

  const generatePreview = (silent = false) =>
    void run('preview', async () => {
      const object = ensureEditableObject(
        editor,
        yamlError,
        pickText(locale, '请先检查 YAML', 'Check YAML first'),
      )
      setIssues([])
      const result = await clusterLifecycleApi.preview(object, editor?.draft?.id)
      session.setPreview(result.yaml)
      if (!silent) {
        notifySuccess(pickText(locale, '已生成运行时 YAML 预览', 'Runtime YAML preview ready'))
      }
    })

  const publish = () =>
    void run('publish', async () => {
      setIssues([])
      const draft = await publishValidatedClusterDraft(editor, yamlError, sourceMissing, locale)
      await session.refreshEditor(draft)
      await reloadList()
      notifySuccess(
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
      await reloadList()
      notifySuccess(
        pickText(
          locale,
          '已复制为新草稿，原草稿仍保留',
          'Copied to a new draft; the original draft remains',
        ),
      )
    })

  const refreshEditorData = () =>
    void run('refresh', async () => {
      if (editor?.draft) await session.refreshEditor(editor.draft)
    })

  return {
    sourceMissing,
    openDraft,
    openPublished,
    save,
    validate,
    generatePreview,
    publish,
    copyAsNewDraft,
    refreshEditorData,
  }
}

export function ClusterLifecyclePage({ locale, onDirtyChange }: ClusterPageProps) {
  const toast = useToast()
  const { runtime, drafts, schema, loading, pageError, load } = useClusterListData()
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<ClusterFilter>('all')
  const [confirm, setConfirm] = useState<ClusterConfirmAction | null>(null)
  const runner = useClusterActionRunner(toast.error)
  const session = useClusterEditorSession(runner.setIssues, runner.setErrorNotice)
  const commands = useClusterEditorCommands(locale, session, runner, load, toast.success)
  const { editor, status, yamlError } = session
  const hasUnsavedChanges = Boolean(editor?.dirty || yamlError)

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

  const selectTab = (nextTab: ClusterEditorTab) => {
    if (nextTab === 'yaml' && editor) {
      session.setYamlText(stringifyClusterYaml(editor.object))
    }
    session.setActiveTab(nextTab)
    if (nextTab === 'preview' && editor && !session.preview && !yamlError) {
      commands.generatePreview(true)
    }
  }

  const confirmed = () => {
    const action = confirm
    setConfirm(null)
    dispatchConfirmedClusterAction(action, editor?.draft, locale, runner.run, {
      closeEditor: session.closeEditor,
      refreshDraft: session.refreshEditor,
      reloadList: load,
      notifySuccess: toast.success,
    })
  }

  const back = () => {
    if (hasUnsavedChanges) setConfirm({ kind: 'back' })
    else session.closeEditor()
  }

  const dialogCopy = confirmDialogCopy(confirm, locale)
  const diffCount = session.diff?.changes.length ?? 0

  return (
    <div className="page-resource cluster-lifecycle">
      {editor ? (
        <div className="route-editor-page cluster-editor">
          <ClusterEditorHeader
            locale={locale}
            current={editor}
            status={status}
            sourceMissing={commands.sourceMissing}
            historyCount={session.history.length}
            busy={runner.busy}
            hasUnsavedChanges={hasUnsavedChanges}
            yamlError={yamlError}
            errorNotice={runner.errorNotice}
            onBack={back}
            onRefresh={commands.refreshEditorData}
            onValidate={commands.validate}
            onSave={commands.save}
            onPublish={commands.publish}
            onCopyAsNewDraft={commands.copyAsNewDraft}
          />
          <ClusterEditorTabs
            locale={locale}
            activeTab={session.activeTab}
            diffCount={diffCount}
            historyCount={session.history.length}
            yamlError={yamlError}
            onChange={selectTab}
          />
          <ClusterEditorTabPanel
            locale={locale}
            activeTab={session.activeTab}
            editor={editor}
            schema={schema}
            status={status}
            diff={session.diff}
            history={session.history}
            issues={runner.issues}
            preview={session.preview}
            yamlText={session.yamlText}
            yamlError={yamlError}
            busy={runner.busy}
            hasUnsavedChanges={hasUnsavedChanges}
            onChangeField={session.changeField}
            onChangeYaml={session.changeYaml}
            onSave={commands.save}
            onSaveAndDiff={commands.save}
            onRefresh={commands.refreshEditorData}
            onGeneratePreview={() => commands.generatePreview(false)}
            onSyncToForm={() => selectTab('form')}
            onRequestConfirm={setConfirm}
          />
        </div>
      ) : (
        <ClusterListView
          locale={locale}
          loading={loading}
          pageError={pageError}
          rows={rows}
          filteredRows={filteredRows}
          query={query}
          filter={filter}
          busy={runner.busy}
          canCreate={!loading && Boolean(schema)}
          onQueryChange={setQuery}
          onFilterChange={setFilter}
          onReload={() => void load()}
          onCreate={() => session.openEditor(null, emptyCluster(schema?.fields.type?.default))}
          onOpenDraft={commands.openDraft}
          onOpenPublished={commands.openPublished}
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
        busy={Boolean(runner.busy)}
        onConfirm={confirmed}
        onCancel={() => setConfirm(null)}
      />
    </div>
  )
}
