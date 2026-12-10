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

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { API_STATUS } from '../../app/constants'
import { ConfirmDialog, useToast } from '../../components/ui'
import { Locale, pickText, translateText } from '../../i18n'
import { routeBindingApi } from '../../services/route-binding-api'
import { ApiError } from '../../services/http'
import type {
  AdminRouteBindingObject,
  RouteBinding,
  RouteBindingDiff,
  RouteBindingHistoryEntry,
  RouteBindingObjectSchema,
  RouteBindingParam,
  RouteBindingPublishStatus,
  RouteBindingValidationIssue,
} from '../../types/api'
import {
  RouteEditorContent,
  RouteEditorContract,
  RouteEditorHeader,
  RouteEditorNotice,
  RouteEditorTabs,
} from './RouteBindingEditorSections'
import type { BusyAction, EditorTab, Notice } from './RouteBindingEditorSections'
import {
  createDefaultRouteBinding,
  hasLegacyRouteExtensions,
  hasLegacyPublishPreference,
  normaliseRouteBindingObject,
  parseRouteBindingYaml,
  routeEditorOptions,
  stringifyRouteBindingYaml,
} from './RouteBindingEditorModel'

type RouteBindingEditorProps = {
  readonly locale: Locale
  readonly mode: 'create' | 'edit'
  readonly binding?: RouteBinding | null
  readonly loading: boolean
  readonly published: boolean
  readonly publishStatus?: RouteBindingPublishStatus | null
  readonly onBack: () => void
  readonly onSaved: (saved?: RouteBinding) => void | Promise<void>
}

function createEmptyObject(): AdminRouteBindingObject {
  return {
    kind: 'AdminRouteBinding',
    metadata: { name: '' },
    spec: {
      entry: { protocol: '', path: '', method: '' },
      backendRef: { type: 'registry', clusterName: '' },
      serviceSelection: { application: '', interface: '', group: '', version: '' },
      invocation: { method: '', timeout: '1s', parameters: [] },
      enabled: false,
    },
  }
}

function errorMessage(error: unknown, fallback: string) {
  return error instanceof Error ? error.message : fallback
}

function routeBindingHydrationKey(
  binding: RouteBinding | null | undefined,
  mode: RouteBindingEditorProps['mode'],
) {
  if (binding) return `${binding.object.metadata.name}:${binding.revision}`
  if (mode === 'create') return 'new-route'
  return ''
}

function errorIssues(error: unknown) {
  return error instanceof ApiError ? error.issues : []
}

function issueFor(issues: RouteBindingValidationIssue[], path: string) {
  return issues.find((issue) => issue.path === path)?.message || ''
}

function currentStatusLabel(
  isEnglish: boolean,
  dirty: boolean,
  published: boolean,
  translate: (value: string) => string,
) {
  if (dirty) return isEnglish ? 'Unsaved changes' : '有未保存改动'
  if (published) return translate('已发布')
  return translate('草稿')
}

function lifecycleStatusLabel(isEnglish: boolean, enabled: boolean) {
  if (enabled) return isEnglish ? 'Enabled' : '已开启'
  return isEnglish ? 'Paused' : '已关闭'
}

function publishSuccessMessage(isEnglish: boolean, deleted: boolean) {
  if (isEnglish) {
    return deleted
      ? 'The route was removed atomically from etcd. Pixiu runtime loading is not acknowledged here.'
      : 'The route was committed atomically to etcd. Pixiu runtime loading is not acknowledged here.'
  }
  return deleted
    ? '当前路由已通过 etcd 事务原子删除；此处不会确认 Pixiu 运行时是否已完成加载。'
    : '当前路由已通过 etcd 事务原子写入；此处不会确认 Pixiu 运行时是否已完成加载。'
}

export function RouteBindingEditor({
  locale,
  mode: initialMode,
  binding,
  loading,
  published: initialPublished,
  publishStatus: initialPublishStatus,
  onBack,
  onSaved,
}: RouteBindingEditorProps) {
  const isEnglish = locale === 'en-US'
  const tx = (value: string) => translateText(locale, value)
  const toast = useToast()
  const [mode, setMode] = useState(initialMode)
  const [object, setObject] = useState<AdminRouteBindingObject>(createEmptyObject)
  const [revision, setRevision] = useState(binding?.revision || 0)
  const [published, setPublished] = useState(initialPublished)
  const [publishStatus, setPublishStatus] = useState<RouteBindingPublishStatus | null>(
    initialPublishStatus || null,
  )
  const [activeTab, setActiveTab] = useState<EditorTab>('form')
  const [busy, setBusy] = useState<BusyAction>('')
  const [dirty, setDirty] = useState(initialMode === 'create')
  const [issues, setIssues] = useState<RouteBindingValidationIssue[]>([])
  const [notice, setNotice] = useState<Notice | null>(null)
  const [previewYaml, setPreviewYaml] = useState('')
  const [routeYaml, setRouteYaml] = useState('')
  const [yamlError, setYamlError] = useState('')
  const [yamlDefaultsApplied, setYamlDefaultsApplied] = useState(false)
  const [schema, setSchema] = useState<RouteBindingObjectSchema | null>(null)
  const [schemaLoading, setSchemaLoading] = useState(true)
  const [schemaError, setSchemaError] = useState('')
  const [diffData, setDiffData] = useState<RouteBindingDiff | null>(null)
  const [historyEntries, setHistoryEntries] = useState<RouteBindingHistoryEntry[]>([])
  const [historyLoading, setHistoryLoading] = useState(false)
  const [pendingRollbackRev, setPendingRollbackRev] = useState<string | null>(null)
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)
  const hydratedBindingKey = useRef('')

  const loadSchema = useCallback(async () => {
    setSchemaLoading(true)
    setSchemaError('')
    try {
      setSchema(await routeBindingApi.schema())
    } catch (error: unknown) {
      setSchema(null)
      setSchemaError(
        errorMessage(
          error,
          isEnglish ? 'Could not load the route schema.' : '无法加载路由 Schema。',
        ),
      )
    } finally {
      setSchemaLoading(false)
    }
  }, [isEnglish])

  useEffect(() => {
    void loadSchema()
  }, [loadSchema])

  useEffect(() => {
    if (loading || schemaLoading || !schema) return
    const bindingKey = routeBindingHydrationKey(binding, initialMode)
    if (!bindingKey) return
    if (hydratedBindingKey.current === bindingKey) return
    let normalized: AdminRouteBindingObject
    const removedLegacyPublish = binding ? hasLegacyPublishPreference(binding.object) : false
    const removedLegacyExtensions = binding ? hasLegacyRouteExtensions(binding.object) : false
    try {
      normalized = binding
        ? normaliseRouteBindingObject(binding.object, schema, true)
        : createDefaultRouteBinding(schema)
    } catch (error: unknown) {
      const message = errorMessage(
        error,
        isEnglish ? 'Route data does not match the schema.' : '路由数据不符合 Schema。',
      )
      if (binding) {
        hydratedBindingKey.current = bindingKey
        setObject(createDefaultRouteBinding(schema))
        setRouteYaml(stringifyRouteBindingYaml(binding.object))
        setYamlError(message)
        setDirty(true)
        setActiveTab('yaml')
        setNotice({ tone: 'error', text: message })
      } else {
        setSchemaError(message)
      }
      return
    }
    hydratedBindingKey.current = bindingKey
    setMode(initialMode)
    setObject(normalized)
    setRevision(binding?.revision || 0)
    setPublished(initialPublished)
    setPublishStatus(initialPublishStatus || null)
    setDirty(initialMode === 'create' || removedLegacyPublish || removedLegacyExtensions)
    setIssues([])
    setNotice(
      removedLegacyPublish || removedLegacyExtensions
        ? {
            tone: 'success',
            text: isEnglish
              ? 'Obsolete no-op route fields were removed. Save this draft to persist the cleanup.'
              : '已移除旧的无效路由字段；保存草稿后才会持久化这次清理。',
          }
        : null,
    )
    setPreviewYaml('')
    setRouteYaml(stringifyRouteBindingYaml(normalized))
    setYamlError('')
    setYamlDefaultsApplied(false)
    setDiffData(null)
    setActiveTab('form')
  }, [
    binding,
    initialMode,
    initialPublishStatus,
    initialPublished,
    isEnglish,
    loading,
    schema,
    schemaLoading,
  ])

  const entry = object.spec.entry
  const signature = useMemo(() => JSON.stringify(object), [object])
  const routeLabel = object.metadata.name || (isEnglish ? 'New API route' : '新建 API 路由')
  const currentStatus = currentStatusLabel(isEnglish, dirty, published, tx)
  const lifecycleStatus = lifecycleStatusLabel(isEnglish, object.spec.enabled)
  const options = useMemo(() => (schema ? routeEditorOptions(schema) : undefined), [schema])

  const editorBlocked = schemaLoading || !schema || Boolean(schemaError)

  const updateObject = (next: AdminRouteBindingObject) => {
    setObject(next)
    setRouteYaml(stringifyRouteBindingYaml(next))
    setYamlError('')
    setYamlDefaultsApplied(false)
    setDirty(true)
    setIssues([])
    setNotice(null)
    setPreviewYaml('')
    setDiffData(null)
  }

  const updateYaml = (value: string) => {
    setRouteYaml(value)
    setDirty(true)
    setIssues([])
    setNotice(null)
    setPreviewYaml('')
    setDiffData(null)

    if (!schema) {
      setYamlError(isEnglish ? 'Route schema is not loaded.' : '路由 Schema 尚未加载。')
      return
    }
    const parsed = parseRouteBindingYaml(value, schema)
    if (!parsed.object) {
      setYamlError(parsed.error)
      setYamlDefaultsApplied(false)
      return
    }
    if (mode === 'edit' && parsed.object.metadata.name !== object.metadata.name) {
      setYamlError(
        isEnglish ? 'metadata.name cannot change while editing.' : '编辑时不能修改 metadata.name。',
      )
      return
    }
    setYamlError('')
    setYamlDefaultsApplied(parsed.defaultsApplied)
    setObject(parsed.object)
  }

  const applyYamlToForm = () => {
    if (!schema) {
      setYamlError(isEnglish ? 'Route schema is not loaded.' : '路由 Schema 尚未加载。')
      return
    }
    const parsed = parseRouteBindingYaml(routeYaml, schema)
    if (!parsed.object) {
      setYamlError(parsed.error)
      return
    }
    if (mode === 'edit' && parsed.object.metadata.name !== object.metadata.name) {
      setYamlError(
        isEnglish ? 'metadata.name cannot change while editing.' : '编辑时不能修改 metadata.name。',
      )
      return
    }
    setObject(parsed.object)
    setRouteYaml(stringifyRouteBindingYaml(parsed.object))
    setYamlError('')
    setYamlDefaultsApplied(false)
    setIssues([])
    setNotice({
      tone: 'success',
      text: isEnglish ? 'YAML is synced to the form.' : 'YAML 已同步到表单。',
    })
  }

  const updateEntry = (key: 'path' | 'method', value: string) =>
    updateObject({
      ...object,
      spec: { ...object.spec, entry: { ...object.spec.entry, [key]: value } },
    })

  const updateTarget = (
    key: 'application' | 'interface' | 'method' | 'version' | 'group' | 'timeout',
    value: string,
  ) => {
    if (key === 'application' || key === 'interface' || key === 'version' || key === 'group') {
      updateObject({
        ...object,
        spec: {
          ...object.spec,
          serviceSelection: { ...object.spec.serviceSelection, [key]: value },
        },
      })
      return
    }
    if (key === 'method') {
      updateObject({
        ...object,
        spec: { ...object.spec, invocation: { ...object.spec.invocation, method: value } },
      })
      return
    }
    updateObject({
      ...object,
      spec: { ...object.spec, invocation: { ...object.spec.invocation, timeout: value } },
    })
  }

  const updateParam = (index: number, patch: Partial<RouteBindingParam>) => {
    const parameters = object.spec.invocation.parameters.map((param, paramIndex) =>
      paramIndex === index ? { ...param, ...patch } : param,
    )
    updateObject({
      ...object,
      spec: { ...object.spec, invocation: { ...object.spec.invocation, parameters } },
    })
  }

  const addParam = () => {
    const nextParam: RouteBindingParam = {
      from: '',
      to: object.spec.invocation.parameters.length,
      type: options?.paramTypes[0] || '',
    }
    updateObject({
      ...object,
      spec: {
        ...object.spec,
        invocation: {
          ...object.spec.invocation,
          parameters: [...object.spec.invocation.parameters, nextParam],
        },
      },
    })
  }

  const removeParam = (index: number) =>
    updateObject({
      ...object,
      spec: {
        ...object.spec,
        invocation: {
          ...object.spec.invocation,
          parameters: object.spec.invocation.parameters.filter(
            (_, paramIndex) => paramIndex !== index,
          ),
        },
      },
    })

  const setRouteEnabled = (enabled: boolean) =>
    updateObject({ ...object, spec: { ...object.spec, enabled } })

  const validate = async () => {
    if (yamlError || editorBlocked || !schema) return
    setBusy('validate')
    setNotice(null)
    try {
      const result = await routeBindingApi.validate(object)
      const normalized = normaliseRouteBindingObject(result.object, schema)
      const changed = JSON.stringify(normalized) !== signature
      setObject(normalized)
      setRouteYaml(stringifyRouteBindingYaml(normalized))
      setYamlError('')
      setYamlDefaultsApplied(false)
      setDirty((current) => current || changed)
      setIssues([])
      setNotice({
        tone: 'success',
        text: isEnglish
          ? 'Configuration is valid. Schema defaults are applied.'
          : '配置校验通过，默认值已补齐。',
      })
    } catch (error: unknown) {
      setIssues(errorIssues(error))
      setNotice({ tone: 'error', text: errorMessage(error, tx('配置校验失败')) })
    } finally {
      setBusy('')
    }
  }

  const saveDraft = async (): Promise<RouteBinding | null> => {
    if (yamlError || editorBlocked || !schema) return null
    if (!object.metadata.name.trim()) {
      const missingName = [
        { path: 'metadata.name', code: 'required', message: tx('请输入路由名称') },
      ]
      setIssues(missingName)
      setNotice({ tone: 'error', text: tx('请先补充必填字段') })
      setActiveTab('form')
      return null
    }
    setBusy('save')
    setNotice(null)
    try {
      const saved =
        mode === 'create'
          ? await routeBindingApi.create(object)
          : await routeBindingApi.update(
              binding?.object.metadata.name || object.metadata.name,
              object,
              revision,
            )
      const normalized = normaliseRouteBindingObject(saved.object, schema)
      setObject(normalized)
      setRouteYaml(stringifyRouteBindingYaml(normalized))
      setYamlError('')
      setYamlDefaultsApplied(false)
      setMode('edit')
      setRevision(saved.revision || 0)
      setDirty(false)
      setIssues([])
      setPreviewYaml('')
      setDiffData(null)
      setPublished(false)
      setNotice({ tone: 'success', text: isEnglish ? 'Draft saved.' : '草稿已保存。' })
      try {
        const nextStatus = await routeBindingApi.status(normalized.metadata.name)
        setPublishStatus(nextStatus)
        setPublished(Boolean(nextStatus.publishedExists && !nextStatus.dirty))
      } catch {
        // The draft was saved successfully. A status refresh is best effort.
      }
      await onSaved(saved)
      return saved
    } catch (error: unknown) {
      setIssues(errorIssues(error))
      setNotice({ tone: 'error', text: errorMessage(error, tx('保存草稿失败')) })
      setActiveTab('form')
      return null
    } finally {
      setBusy('')
    }
  }

  const publish = async () => {
    if (yamlError || editorBlocked || !schema) return
    let publishRevision = revision
    if (dirty || mode === 'create' || revision === 0) {
      const saved = await saveDraft()
      if (!saved) return
      publishRevision = saved.revision
    }
    if (!publishRevision) {
      setNotice({
        tone: 'error',
        text: isEnglish
          ? 'Draft revision is missing. Refresh and try again.'
          : '草稿版本缺失，请刷新后重试。',
      })
      return
    }
    setBusy('publish')
    setNotice(null)
    try {
      const routeName = object.metadata.name
      const result = await routeBindingApi.publish(routeName, publishRevision)
      const nextStatus = await routeBindingApi.status(routeName)
      setPublishStatus(nextStatus)
      setPublished(Boolean(nextStatus.publishedExists && !nextStatus.dirty))
      setDirty(false)
      setDiffData(null)
      setNotice({
        tone: 'success',
        text: publishSuccessMessage(isEnglish, result.deletedCount > 0),
      })
      await onSaved()
    } catch (error: unknown) {
      setIssues(errorIssues(error))
      const conflict = error instanceof ApiError && error.code === API_STATUS.CONCURRENT
      let message = errorMessage(error, tx('发布失败，请刷新后重试'))
      if (conflict) {
        message = isEnglish
          ? 'The draft changed. Refresh and review it before publishing.'
          : '草稿已更新，请刷新并确认内容后再发布。'
      }
      setNotice({
        tone: 'error',
        text: message,
      })
    } finally {
      setBusy('')
    }
  }

  const loadDiff = async (overrideName?: string) => {
    const targetName = overrideName ?? object.metadata.name
    if (!overrideName && (mode === 'create' || dirty)) {
      setActiveTab('diff')
      return
    }
    setActiveTab('diff')
    setBusy('diff')
    setNotice(null)
    try {
      setDiffData(await routeBindingApi.diff(targetName))
      setIssues([])
    } catch (error: unknown) {
      setIssues(errorIssues(error))
      setNotice({ tone: 'error', text: errorMessage(error, tx('加载 Diff 失败')) })
    } finally {
      setBusy('')
    }
  }

  const saveAndLoadDiff = async () => {
    const saved = await saveDraft()
    if (!saved) return
    await loadDiff(saved.object.metadata.name)
  }

  const loadHistory = async () => {
    if (mode === 'create' || !object.metadata.name) return
    setHistoryLoading(true)
    setNotice(null)
    try {
      setHistoryEntries(await routeBindingApi.history(object.metadata.name))
    } catch (error: unknown) {
      setNotice({ tone: 'error', text: errorMessage(error, tx('加载历史失败')) })
    } finally {
      setHistoryLoading(false)
    }
  }

  const requestRollback = (historyRevision: string) => {
    if (mode !== 'edit' || dirty || yamlError || !schema) return
    const selected = historyEntries.find((entry) => entry.revision === historyRevision)
    if (!selected) return
    setPendingRollbackRev(historyRevision)
  }

  const confirmRollback = async () => {
    if (!pendingRollbackRev || mode !== 'edit' || dirty || yamlError || !schema) return
    const historyRevision = pendingRollbackRev
    const selected = historyEntries.find((entry) => entry.revision === historyRevision)
    if (!selected) {
      setPendingRollbackRev(null)
      return
    }
    setBusy('publish')
    setNotice(null)
    try {
      const name = object.metadata.name
      await routeBindingApi.rollback(name, historyRevision, { expectedRevision: revision })
      setPendingRollbackRev(null)
      if (!selected.object) {
        toast.success(
          pickText(
            locale,
            `已回滚至删除快照 rev ${historyRevision}`,
            `Rolled back to deletion rev ${historyRevision}`,
          ),
        )
        await onSaved()
        onBack()
        return
      }
      const [binding, nextStatus, history] = await Promise.all([
        routeBindingApi.detail(name, 'draft'),
        routeBindingApi.status(name),
        routeBindingApi.history(name),
      ])
      const normalized = normaliseRouteBindingObject(binding.object, schema)
      setObject(normalized)
      setRevision(binding.revision)
      setRouteYaml(stringifyRouteBindingYaml(normalized))
      setPublishStatus(nextStatus)
      setPublished(Boolean(nextStatus.publishedExists && !nextStatus.dirty))
      setHistoryEntries(history)
      setDirty(false)
      const msg = isEnglish
        ? `Rolled back to revision ${historyRevision}.`
        : `已回滚到历史版本 rev ${historyRevision}。`
      setNotice({ tone: 'success', text: msg })
      toast.success(msg)
      await onSaved()
    } catch (error: unknown) {
      setPendingRollbackRev(null)
      setNotice({ tone: 'error', text: errorMessage(error, tx('回滚失败，请刷新后重试')) })
    } finally {
      setBusy('')
    }
  }

  const preview = async (tab: 'preview' | 'yaml' = 'preview') => {
    if (yamlError || editorBlocked || !schema) return
    setActiveTab(tab)
    setBusy('preview')
    setNotice(null)
    try {
      const result = await routeBindingApi.preview(object)
      const normalized = normaliseRouteBindingObject(result.object, schema)
      setObject(normalized)
      setRouteYaml(stringifyRouteBindingYaml(normalized))
      setYamlError('')
      setYamlDefaultsApplied(false)
      setDirty((current) => current || JSON.stringify(normalized) !== signature)
      setPreviewYaml(result.yaml)
      setIssues([])
    } catch (error: unknown) {
      setIssues(errorIssues(error))
      setNotice({ tone: 'error', text: errorMessage(error, tx('生成预览失败')) })
    } finally {
      setBusy('')
    }
  }

  const confirmDeleteRoute = async () => {
    const name = object.metadata.name.trim()
    if (!name || busy !== '') return
    setBusy('delete')
    setNotice(null)
    try {
      await routeBindingApi.remove(name, revision)
      setDeleteConfirmOpen(false)
      toast.success(pickText(locale, `路由「${name}」已删除。`, `Route “${name}” deleted.`))
      onBack()
    } catch (error: unknown) {
      const msg = errorMessage(error, isEnglish ? 'Failed to delete route.' : '删除路由失败。')
      setNotice({ tone: 'error', text: msg })
      toast.error(msg)
    } finally {
      setBusy('')
    }
  }

  const changeTab = (tab: EditorTab) => {
    setActiveTab(tab)
    if (tab === 'diff' && !diffData) {
      void loadDiff()
      return
    }
    if (tab === 'history') {
      void loadHistory()
      return
    }
    if (tab === 'preview' && !previewYaml) void preview()
  }

  const issueMessage = (path: string) => issueFor(issues, path)
  const pendingRollbackEntry = pendingRollbackRev
    ? historyEntries.find((entry) => entry.revision === pendingRollbackRev)
    : undefined
  const rollbackDialogTitle = pendingRollbackEntry?.object
    ? pickText(
        locale,
        `确认回滚到 rev ${pendingRollbackRev}？`,
        `Roll back to revision ${pendingRollbackRev}?`,
      )
    : pickText(
        locale,
        `确认回滚至删除快照 rev ${pendingRollbackRev}？`,
        `Roll back to deletion snapshot ${pendingRollbackRev}?`,
      )
  const rollbackDialogDesc = pendingRollbackEntry?.object
    ? pickText(
        locale,
        '回滚会立即将该历史快照重新发布为当前生效配置，并生成一条新的发布历史记录。',
        'Rolling back republishes this historical snapshot immediately and appends a new history entry.',
      )
    : pickText(
        locale,
        '该历史快照代表路由已删除状态，继续操作将从当前网关中移除此路由。',
        'This snapshot represents a deleted route and will remove the route from Pixiu.',
      )

  return (
    <div className="page-resource route-editor-page route-binding-editor">
      <RouteEditorHeader
        isEnglish={isEnglish}
        routeLabel={routeLabel}
        entry={entry}
        publishStatus={publishStatus}
        dirty={dirty}
        published={published}
        enabled={object.spec.enabled}
        currentStatus={currentStatus}
        lifecycleStatus={lifecycleStatus}
        busy={busy}
        yamlError={yamlError}
        actionsDisabled={editorBlocked}
        canCopyLink={mode === 'edit' && Boolean(object.metadata.name)}
        onBack={onBack}
        onValidate={() => void validate()}
        onSave={() => void saveDraft()}
        onPublish={() => void publish()}
      />
      <RouteEditorContract isEnglish={isEnglish} />
      {notice && <RouteEditorNotice notice={notice} />}
      {schemaError && (
        <div className="route-editor-notice error" role="alert">
          <span>{schemaError}</span>
          <button className="secondary" type="button" onClick={() => void loadSchema()}>
            {isEnglish ? 'Retry schema' : '重试加载 Schema'}
          </button>
        </div>
      )}
      <RouteEditorTabs
        isEnglish={isEnglish}
        activeTab={activeTab}
        diffCount={diffData?.changes.length}
        historyCount={historyEntries.length}
        onChange={changeTab}
      />
      <RouteEditorContent
        isEnglish={isEnglish}
        loading={loading || schemaLoading || Boolean(schemaError) || !schema}
        activeTab={activeTab}
        mode={mode}
        object={object}
        busy={busy}
        diffData={diffData}
        needsSaveForDiff={mode === 'create' || dirty}
        previewYaml={previewYaml}
        routeYaml={routeYaml}
        yamlError={yamlError}
        yamlDefaultsApplied={yamlDefaultsApplied}
        options={options}
        issueMessage={issueMessage}
        onNameChange={(name) =>
          updateObject({
            ...object,
            metadata: { ...object.metadata, name },
          })
        }
        onEntryChange={updateEntry}
        onTargetChange={updateTarget}
        onParamAdd={addParam}
        onParamUpdate={updateParam}
        onParamRemove={removeParam}
        onEnabledChange={setRouteEnabled}
        onRequestDelete={mode === 'edit' ? () => setDeleteConfirmOpen(true) : undefined}
        onRefreshDiff={() => void loadDiff()}
        onSaveAndDiff={() => void saveAndLoadDiff()}
        onApplyYaml={applyYamlToForm}
        onChangeYaml={updateYaml}
        onPreview={() => void preview()}
        historyEntries={historyEntries}
        historyLoading={historyLoading}
        canRollback={mode === 'edit' && !dirty && !yamlError && busy === ''}
        onRollback={requestRollback}
      />
      <ConfirmDialog
        open={Boolean(pendingRollbackRev)}
        locale={locale}
        title={rollbackDialogTitle}
        description={rollbackDialogDesc}
        confirmLabel={
          busy === 'publish'
            ? pickText(locale, '回滚中…', 'Rolling back…')
            : pickText(locale, '确认回滚', 'Roll back')
        }
        tone={pendingRollbackEntry?.object ? 'primary' : 'danger'}
        busy={busy === 'publish'}
        onCancel={() => setPendingRollbackRev(null)}
        onConfirm={() => void confirmRollback()}
      />
      <ConfirmDialog
        open={deleteConfirmOpen}
        locale={locale}
        title={pickText(locale, `确认删除路由「${routeLabel}」？`, `Delete route “${routeLabel}”?`)}
        description={pickText(
          locale,
          '删除后将移除该路由的草稿与已发布配置，发布历史仍会保留以便后续恢复。',
          'This removes both the draft and published configuration for this route. Published history remains available for recovery.',
        )}
        confirmLabel={
          busy === 'delete'
            ? pickText(locale, '删除中…', 'Deleting…')
            : pickText(locale, '确认删除', 'Delete route')
        }
        tone="danger"
        busy={busy === 'delete'}
        onCancel={() => setDeleteConfirmOpen(false)}
        onConfirm={() => void confirmDeleteRoute()}
      />
    </div>
  )
}
