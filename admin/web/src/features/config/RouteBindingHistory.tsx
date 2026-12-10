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
import { ChevronDown, ChevronRight, GitCommitHorizontal, RotateCcw } from 'lucide-react'
import type { AdminRouteBindingObject, RouteBindingHistoryEntry } from '../../types/api'
import { stringifyRouteBindingYaml } from './RouteBindingEditorModel'
import { routeHistoryChanges, type RouteHistoryChange } from './RouteBindingHistoryModel'
import { computeYamlDiff } from './yamlDiff'
import { YamlDiffView } from './YamlDiffView'

type RouteBindingHistoryListProps = {
  readonly isEnglish: boolean
  readonly entries: RouteBindingHistoryEntry[]
  readonly canRollback: boolean
  readonly action: 'rollback' | 'restore'
  readonly actionDisabled?: boolean
  readonly busyRevision?: string | null
  readonly includeDeletedAction?: boolean
  readonly onAction: (revision: string) => void
}

type CommitDetailTab = 'diff' | 'snapshot'

export function RouteBindingHistoryList({
  isEnglish,
  entries,
  canRollback,
  action,
  actionDisabled = false,
  busyRevision = null,
  includeDeletedAction = false,
  onAction,
}: RouteBindingHistoryListProps) {
  const revisions = entries
    .map((entry, index) => ({ entry, previous: entries[index - 1] }))
    .reverse()

  return (
    <div className="git-history-timeline">
      {revisions.map(({ entry, previous }, displayIndex) => (
        <GitCommitRow
          key={entry.revision}
          isEnglish={isEnglish}
          entry={entry}
          previous={previous}
          isLatest={displayIndex === 0}
          isLast={displayIndex === revisions.length - 1}
          canRollback={canRollback}
          action={action}
          actionDisabled={actionDisabled}
          busyRevision={busyRevision}
          includeDeletedAction={includeDeletedAction}
          onAction={onAction}
        />
      ))}
    </div>
  )
}

type GitCommitRowProps = Omit<RouteBindingHistoryListProps, 'entries'> & {
  readonly entry: RouteBindingHistoryEntry
  readonly previous?: RouteBindingHistoryEntry
  readonly isLatest: boolean
  readonly isLast: boolean
}

function formatEndpointLabel(entry: RouteBindingHistoryEntry): string {
  const method = entry.object?.spec.entry.method?.toUpperCase() || 'HTTP'
  const path = entry.object?.spec.entry.path || ''
  return path ? `${method} ${path}` : method
}

function formatChangeListMessage(changes: RouteHistoryChange[], isEnglish: boolean): string {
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

function buildCommitMessage(
  entry: RouteBindingHistoryEntry,
  previous: RouteBindingHistoryEntry | undefined,
  changes: RouteHistoryChange[],
  isEnglish: boolean,
): string {
  if (!entry.object) return isEnglish ? 'Delete API route' : '删除路由'
  const endpoint = formatEndpointLabel(entry)
  if (!previous) {
    return isEnglish ? `Initial publish ${endpoint}` : `首次发布 ${endpoint}`
  }
  if (!previous.object) {
    return isEnglish ? `Republish after deletion (${endpoint})` : `删除后重新发布 ${endpoint}`
  }
  if (changes.length === 0) {
    return isEnglish
      ? `Republish identical config (same as rev ${previous.revision})`
      : `重新发布（配置与 rev ${previous.revision} 一致）`
  }
  return formatChangeListMessage(changes, isEnglish)
}

function commitNodeClass(entry: RouteBindingHistoryEntry, isCurrentActive: boolean): string {
  if (!entry.object) return 'git-node is-deleted'
  if (isCurrentActive) return 'git-node is-current'
  return 'git-node'
}

function historyKindClass(entry: RouteBindingHistoryEntry, isCurrentActive: boolean): string {
  if (!entry.object) return 'route-history-kind is-deleted'
  if (isCurrentActive) return 'route-history-kind is-current'
  return 'route-history-kind'
}

function historyActionLabel(action: 'rollback' | 'restore', isEnglish: boolean): string {
  if (action === 'restore') return isEnglish ? 'Restore' : '恢复此版本'
  return isEnglish ? 'Roll back' : '回滚到此版本'
}

function historySnapshotLabel(
  entry: RouteBindingHistoryEntry,
  previous: RouteBindingHistoryEntry | undefined,
  isCurrentActive: boolean,
  isEnglish: boolean,
): string {
  if (!entry.object) return isEnglish ? 'Deleted' : '已删除'
  if (isCurrentActive) return isEnglish ? 'LIVE' : '当前生效'
  if (!previous) return isEnglish ? 'Initial' : '首次发布'
  if (!previous.object) return isEnglish ? 'Republished' : '重新发布'
  return isEnglish ? 'Snapshot' : '发布快照'
}

function commitActionText(
  busyRevision: string | null,
  revision: string,
  action: 'rollback' | 'restore',
  isEnglish: boolean,
): string {
  if (busyRevision === revision) return isEnglish ? 'Restoring…' : '恢复中…'
  return historyActionLabel(action, isEnglish)
}

function GitCommitDetailPanel({
  isEnglish,
  entry,
  changes,
  detailTab,
  beforeYaml,
  afterYaml,
  diffFilename,
  onSelectTab,
}: Readonly<{
  isEnglish: boolean
  entry: RouteBindingHistoryEntry
  changes: RouteHistoryChange[]
  detailTab: CommitDetailTab
  beforeYaml: string
  afterYaml: string
  diffFilename: string
  onSelectTab: (tab: CommitDetailTab) => void
}>) {
  return (
    <div className="git-commit-detail">
      <div className="git-commit-detail-bar">
        <fieldset
          className="filters filter-fieldset"
          aria-label={isEnglish ? 'Commit detail view' : '版本详情视图'}
        >
          <button
            type="button"
            className={`filter${detailTab === 'diff' ? ' active' : ''}`}
            onClick={() => onSelectTab('diff')}
          >
            {isEnglish ? 'YAML Diff' : '变更 Diff'}
          </button>
          {entry.object && (
            <button
              type="button"
              className={`filter${detailTab === 'snapshot' ? ' active' : ''}`}
              onClick={() => onSelectTab('snapshot')}
            >
              {isEnglish ? 'Snapshot' : '完整快照'}
            </button>
          )}
        </fieldset>
        {changes.length > 0 && (
          <div className="git-commit-field-chips">
            {changes.map((change) => (
              <span className="git-commit-chip" key={change.field}>
                <strong>{change.field}</strong>
                <code className="history-val before">{change.before}</code>
                <span aria-hidden="true">→</span>
                <code className="history-val after">{change.after}</code>
              </span>
            ))}
          </div>
        )}
      </div>

      {detailTab === 'diff' ? (
        <YamlDiffView
          beforeYaml={beforeYaml}
          afterYaml={afterYaml}
          isEnglish={isEnglish}
          filename={diffFilename}
          compact
        />
      ) : (
        <RouteBindingHistorySnapshot object={entry.object} isEnglish={isEnglish} />
      )}
    </div>
  )
}

function GitCommitRow({
  isEnglish,
  entry,
  previous,
  isLatest,
  isLast,
  canRollback,
  action,
  actionDisabled = false,
  busyRevision = null,
  includeDeletedAction = false,
  onAction,
}: GitCommitRowProps) {
  const [expanded, setExpanded] = useState(isLatest)
  const [detailTab, setDetailTab] = useState<CommitDetailTab>('diff')
  const language = isEnglish ? 'en-US' : 'zh-CN'
  const isCurrentActive = isLatest && Boolean(entry.object) && action === 'rollback'
  const actionText = commitActionText(busyRevision, entry.revision, action, isEnglish)
  const snapshotLabel = historySnapshotLabel(entry, previous, isCurrentActive, isEnglish)
  const changes = useMemo(
    () => routeHistoryChanges(entry, previous, isEnglish),
    [entry, previous, isEnglish],
  )
  const commitMessage = buildCommitMessage(entry, previous, changes, isEnglish)
  const beforeYaml = useMemo(
    () => (previous?.object ? stringifyRouteBindingYaml(previous.object) : ''),
    [previous],
  )
  const afterYaml = useMemo(
    () => (entry.object ? stringifyRouteBindingYaml(entry.object) : ''),
    [entry],
  )
  const diffStats = useMemo(
    () => computeYamlDiff(beforeYaml, afterYaml, 3),
    [beforeYaml, afterYaml],
  )
  const showAction = !isCurrentActive && Boolean(entry.object || includeDeletedAction)
  const disabled = !canRollback || actionDisabled || busyRevision !== null || !showAction
  const diffFilename = previous
    ? `rev ${previous.revision} → rev ${entry.revision} · route-binding.yaml`
    : `rev ${entry.revision} · route-binding.yaml`

  return (
    <div className={`git-commit-item${isLast ? ' is-last' : ''}`}>
      <div className="git-commit-rail" aria-hidden="true">
        <span className={commitNodeClass(entry, isCurrentActive)} />
        {!isLast && <span className="git-rail-line" />}
      </div>

      <article className={`git-commit-card${isCurrentActive ? ' is-current' : ''}`}>
        <div className="git-commit-row-top">
          <button
            type="button"
            className="git-commit-toggle-btn"
            aria-expanded={expanded}
            onClick={() => setExpanded((current) => !current)}
          >
            <span className="git-commit-chevron">
              {expanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
            </span>
            <span className="git-commit-main">
              <span className="git-commit-headline">
                <code className="git-commit-hash">
                  <GitCommitHorizontal size={13} />
                  rev {entry.revision}
                </code>
                <span className={historyKindClass(entry, isCurrentActive)}>{snapshotLabel}</span>
                <strong className="git-commit-title">{commitMessage}</strong>
              </span>
              <span className="git-commit-meta">
                <time dateTime={entry.publishedAt}>
                  {new Date(entry.publishedAt).toLocaleString(language)}
                </time>
                <span className="git-commit-diffstat">
                  <span className="git-stat-add">+{diffStats.additions}</span>
                  <span className="git-stat-del">-{diffStats.deletions}</span>
                </span>
                {entry.object && (
                  <span className="route-history-record-ids">
                    {isEnglish ? 'Resource' : '资源'} {entry.resourceId ?? '—'} ·{' '}
                    {isEnglish ? 'Method' : '方法'} {entry.methodId ?? '—'}
                  </span>
                )}
              </span>
            </span>
          </button>

          <div className="git-commit-row-actions">
            {isCurrentActive && (
              <span className="route-history-current-note">
                {isEnglish ? 'Current live' : '当前运行版本'}
              </span>
            )}
            {showAction && (
              <button
                className="secondary git-rollback-btn"
                type="button"
                disabled={disabled}
                onClick={() => onAction(entry.revision)}
              >
                <RotateCcw size={13} />
                {actionText}
              </button>
            )}
          </div>
        </div>

        {expanded && (
          <GitCommitDetailPanel
            isEnglish={isEnglish}
            entry={entry}
            changes={changes}
            detailTab={detailTab}
            beforeYaml={beforeYaml}
            afterYaml={afterYaml}
            diffFilename={diffFilename}
            onSelectTab={setDetailTab}
          />
        )}
      </article>
    </div>
  )
}

function RouteBindingHistorySnapshot({
  object,
  isEnglish,
}: {
  readonly object: AdminRouteBindingObject | undefined
  readonly isEnglish: boolean
}) {
  if (!object) {
    return <div className="route-history-deleted">{isEnglish ? 'Route deleted' : '路由已删除'}</div>
  }

  const { spec } = object
  const { invocation, serviceSelection: service, entry, backendRef: backend } = spec
  const parameters = invocation.parameters || []
  const method = (entry.method || 'HTTP').toUpperCase()

  return (
    <div className="route-history-snapshot-body">
      <div className="route-history-inline-entry">
        <span className={`method ${method.toLowerCase()}`}>{method}</span>
        <code>{entry.path || '—'}</code>
      </div>

      <div className="route-history-details">
        <div className="route-history-detail">
          <small>{isEnglish ? 'DUBBO SERVICE' : 'DUBBO 服务'}</small>
          <strong>{service.application || '—'}</strong>
          <code title={service.interface || undefined}>{service.interface || '—'}</code>
        </div>
        <div className="route-history-detail">
          <small>{isEnglish ? 'INVOCATION' : '调用'}</small>
          <strong>{invocation.method || '—'}</strong>
          <span>
            {isEnglish ? 'Group' : '分组'} {service.group || '—'} · {isEnglish ? 'Version' : '版本'}{' '}
            {service.version || '—'}
          </span>
        </div>
        <div className="route-history-detail">
          <small>{isEnglish ? 'ROUTE SETTINGS' : '路由设置'}</small>
          <strong>{routeStatusLabel(spec.enabled, isEnglish)}</strong>
          <span>
            {isEnglish ? 'Timeout' : '超时'} {invocation.timeout || '—'} · {backend.type || '—'}{' '}
            {backend.clusterName || ''}
          </span>
        </div>
      </div>

      <div className="route-history-parameters">
        <small>{isEnglish ? 'HTTP → DUBBO ARGUMENTS' : 'HTTP → Dubbo 参数映射'}</small>
        {parameters.length > 0 ? (
          <ul>
            {parameters.map((parameter, index) => (
              <li key={`${parameter.from}-${parameter.to}-${index}`}>
                <code>
                  {parameter.from} → arg[{parameter.to}] · {parameter.type}
                </code>
              </li>
            ))}
          </ul>
        ) : (
          <span>{isEnglish ? 'No argument mappings' : '无参数映射'}</span>
        )}
      </div>
    </div>
  )
}

function routeStatusLabel(enabled: boolean | undefined, isEnglish: boolean) {
  if (enabled === false) return isEnglish ? 'Disabled' : '已停用'
  return isEnglish ? 'Enabled' : '已启用'
}
