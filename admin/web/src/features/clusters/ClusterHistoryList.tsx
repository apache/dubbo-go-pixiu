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
import type { Locale } from '../../i18n'
import type { ClusterHistory } from '../../services/cluster-lifecycle-api'
import { computeYamlDiff } from '../config/yamlDiff'
import { YamlDiffView } from '../config/YamlDiffView'
import { stringifyClusterYaml } from './ClusterEditorModel'
import { buildClusterCommitMessage, clusterHistoryChanges } from './clusterDisplay'

type ClusterHistoryListProps = Readonly<{
  locale: Locale
  entries: ClusterHistory[]
  publishedExists: boolean
  canRollback: boolean
  busy: boolean
  onRollback: (revision: number) => void
}>

type CommitDetailTab = 'diff' | 'snapshot'

function snapshotBadgeLabel(
  isCurrentLive: boolean,
  hasPrevious: boolean,
  isEnglish: boolean,
): string {
  if (isCurrentLive) return isEnglish ? 'LIVE' : '当前生效'
  if (!hasPrevious) return isEnglish ? 'Initial' : '首次发布'
  return isEnglish ? 'Snapshot' : '发布快照'
}

function ClusterCommitDetailPanel({
  isEnglish,
  detailTab,
  changes,
  beforeYaml,
  afterYaml,
  diffFilename,
  onSelectTab,
}: Readonly<{
  isEnglish: boolean
  detailTab: CommitDetailTab
  changes: ReturnType<typeof clusterHistoryChanges>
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
          <button
            type="button"
            className={`filter${detailTab === 'snapshot' ? ' active' : ''}`}
            onClick={() => onSelectTab('snapshot')}
          >
            {isEnglish ? 'Snapshot' : '完整快照'}
          </button>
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
        <div className="git-commit-snapshot">
          <pre className="route-preview-code">{afterYaml}</pre>
        </div>
      )}
    </div>
  )
}

function ClusterCommitAction({
  isCurrentLive,
  isEnglish,
  canRollback,
  busy,
  onRollback,
}: Readonly<{
  isCurrentLive: boolean
  isEnglish: boolean
  canRollback: boolean
  busy: boolean
  onRollback: () => void
}>) {
  if (isCurrentLive) {
    return (
      <span className="route-history-current-note">
        {isEnglish ? 'Current live' : '当前运行版本'}
      </span>
    )
  }
  return (
    <button
      type="button"
      className="secondary git-rollback-btn"
      disabled={!canRollback || busy}
      onClick={onRollback}
    >
      <RotateCcw size={13} aria-hidden="true" />
      {isEnglish ? 'Restore and publish' : '恢复并发布'}
    </button>
  )
}

function ClusterCommitRow({
  locale,
  entry,
  previous,
  isLatest,
  isLast,
  publishedExists,
  canRollback,
  busy,
  onRollback,
}: Readonly<{
  locale: Locale
  entry: ClusterHistory
  previous?: ClusterHistory
  isLatest: boolean
  isLast: boolean
  publishedExists: boolean
  canRollback: boolean
  busy: boolean
  onRollback: (revision: number) => void
}>) {
  const isEnglish = locale === 'en-US'
  const [expanded, setExpanded] = useState(isLatest)
  const [detailTab, setDetailTab] = useState<CommitDetailTab>('diff')
  const isCurrentLive = isLatest && publishedExists
  const changes = useMemo(
    () => clusterHistoryChanges(entry, previous, isEnglish),
    [entry, isEnglish, previous],
  )
  const commitMessage = buildClusterCommitMessage(entry, previous, changes, isEnglish)
  const beforeYaml = useMemo(
    () => (previous ? stringifyClusterYaml(previous.object) : ''),
    [previous],
  )
  const afterYaml = useMemo(() => stringifyClusterYaml(entry.object), [entry])
  const diffStats = useMemo(
    () => computeYamlDiff(beforeYaml, afterYaml, 3),
    [afterYaml, beforeYaml],
  )
  const diffFilename = previous
    ? `rev ${previous.revision} → rev ${entry.revision} · cluster.yaml`
    : `rev ${entry.revision} · cluster.yaml`

  return (
    <div className={`git-commit-item${isLast ? ' is-last' : ''}`}>
      <div className="git-commit-rail" aria-hidden="true">
        <span className={isCurrentLive ? 'git-node is-current' : 'git-node'} />
        {!isLast && <span className="git-rail-line" />}
      </div>

      <article className={`git-commit-card${isCurrentLive ? ' is-current' : ''}`}>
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
                <span className={`route-history-kind${isCurrentLive ? ' is-current' : ''}`}>
                  {snapshotBadgeLabel(isCurrentLive, Boolean(previous), isEnglish)}
                </span>
                <strong className="git-commit-title">{commitMessage}</strong>
              </span>
              <span className="git-commit-meta">
                <time dateTime={entry.publishedAt}>
                  {new Date(entry.publishedAt).toLocaleString(locale)}
                </time>
                <span className="git-commit-diffstat">
                  <span className="git-stat-add">+{diffStats.additions}</span>
                  <span className="git-stat-del">-{diffStats.deletions}</span>
                </span>
                <span className="route-history-record-ids">
                  {isEnglish ? 'Cluster' : '集群'} {entry.object.metadata.name || '—'} ·{' '}
                  {isEnglish ? 'Runtime ID' : '运行时 ID'} {entry.runtimeId}
                </span>
              </span>
            </span>
          </button>

          <div className="git-commit-row-actions">
            <ClusterCommitAction
              isCurrentLive={isCurrentLive}
              isEnglish={isEnglish}
              canRollback={canRollback}
              busy={busy}
              onRollback={() => onRollback(entry.revision)}
            />
          </div>
        </div>

        {expanded && (
          <ClusterCommitDetailPanel
            isEnglish={isEnglish}
            detailTab={detailTab}
            changes={changes}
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

export function ClusterHistoryList({
  locale,
  entries,
  publishedExists,
  canRollback,
  busy,
  onRollback,
}: ClusterHistoryListProps) {
  const orderedAsc = useMemo(() => [...entries].sort((a, b) => a.revision - b.revision), [entries])
  const revisions = useMemo(
    () => orderedAsc.map((entry, index) => ({ entry, previous: orderedAsc[index - 1] })).reverse(),
    [orderedAsc],
  )

  return (
    <div className="git-history-timeline">
      {revisions.map(({ entry, previous }, displayIndex) => (
        <ClusterCommitRow
          key={entry.revision}
          locale={locale}
          entry={entry}
          previous={previous}
          isLatest={displayIndex === 0}
          isLast={displayIndex === revisions.length - 1}
          publishedExists={publishedExists}
          canRollback={canRollback}
          busy={busy}
          onRollback={onRollback}
        />
      ))}
    </div>
  )
}
