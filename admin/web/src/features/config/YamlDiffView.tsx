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
import { FileCode2, UnfoldVertical } from 'lucide-react'
import { computeYamlDiff, type YamlDiffLine, type YamlDiffLineType } from './yamlDiff'

type YamlDiffViewProps = {
  readonly beforeYaml: string
  readonly afterYaml: string
  readonly isEnglish: boolean
  readonly filename?: string
  readonly compact?: boolean
}

function lineMarker(type: YamlDiffLineType): string {
  if (type === 'add') return '+'
  if (type === 'remove') return '-'
  return ' '
}

function YamlDiffRows({ lines }: { readonly lines: YamlDiffLine[] }) {
  return (
    <>
      {lines.map((line, index) => (
        <div
          className={`git-diff-line is-${line.type}`}
          key={`${line.type}-${line.oldLine ?? 'n'}-${line.newLine ?? 'n'}-${index}`}
        >
          <span className="git-diff-ln">{line.oldLine ?? ''}</span>
          <span className="git-diff-ln">{line.newLine ?? ''}</span>
          <span className="git-diff-sign" aria-hidden="true">
            {lineMarker(line.type)}
          </span>
          <code className="git-diff-code">{line.text || ' '}</code>
        </div>
      ))}
    </>
  )
}

function contextToggleLabel(showAllContext: boolean, isEnglish: boolean): string {
  if (showAllContext) return isEnglish ? 'Collapse context' : '仅看变更上下文'
  return isEnglish ? 'Show full file' : '展开全文'
}

export function YamlDiffView({
  beforeYaml,
  afterYaml,
  isEnglish,
  filename = 'route-binding.yaml',
  compact = false,
}: YamlDiffViewProps) {
  const diff = useMemo(() => computeYamlDiff(beforeYaml, afterYaml, 3), [beforeYaml, afterYaml])
  const [expandedFolds, setExpandedFolds] = useState<Record<string, boolean>>({})
  const [showAllContext, setShowAllContext] = useState(false)

  const hasFoldedChunks = diff.chunks.some((chunk) => chunk.kind === 'folded')
  const expandChunk = (id: string) => {
    setExpandedFolds((current) => ({ ...current, [id]: true }))
  }

  return (
    <div className={`git-diff-box${compact ? ' is-compact' : ''}`}>
      <div className="git-diff-header">
        <span className="git-diff-filename">
          <FileCode2 size={14} />
          <code>{filename}</code>
        </span>
        <div className="git-diff-stats">
          <span className="git-stat-add">+{diff.additions}</span>
          <span className="git-stat-del">-{diff.deletions}</span>
          {hasFoldedChunks && (
            <button
              type="button"
              className="link-btn git-diff-context-btn"
              onClick={() => setShowAllContext((current) => !current)}
            >
              {contextToggleLabel(showAllContext, isEnglish)}
            </button>
          )}
        </div>
      </div>

      <section className="git-diff-body" aria-label={filename}>
        {showAllContext ? (
          <YamlDiffRows lines={diff.lines} />
        ) : (
          diff.chunks.map((chunk, idx) => {
            if (chunk.kind === 'lines') {
              return <YamlDiffRows key={`lines-${idx}`} lines={chunk.lines} />
            }
            if (expandedFolds[chunk.id]) {
              return <YamlDiffRows key={chunk.id} lines={chunk.lines} />
            }
            return (
              <button
                type="button"
                className="git-diff-fold-btn"
                key={chunk.id}
                onClick={() => expandChunk(chunk.id)}
              >
                <UnfoldVertical size={13} />
                <span>
                  {isEnglish
                    ? `Expand ${chunk.lines.length} unchanged lines`
                    : `展开 ${chunk.lines.length} 行未变更内容`}
                </span>
              </button>
            )
          })
        )}
      </section>
    </div>
  )
}
