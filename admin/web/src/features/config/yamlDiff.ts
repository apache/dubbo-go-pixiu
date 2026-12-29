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

export type YamlDiffLineType = 'context' | 'add' | 'remove'

export type YamlDiffLine = {
  readonly type: YamlDiffLineType
  readonly oldLine: number | null
  readonly newLine: number | null
  readonly text: string
}

export type YamlDiffChunk =
  | { readonly kind: 'lines'; readonly id: string; readonly lines: YamlDiffLine[] }
  | { readonly kind: 'folded'; readonly id: string; readonly lines: YamlDiffLine[] }

export type YamlDiffResult = {
  readonly lines: YamlDiffLine[]
  readonly chunks: YamlDiffChunk[]
  readonly additions: number
  readonly deletions: number
}

function splitLines(text: string): string[] {
  const normalized = text.replace(/\r\n/g, '\n')
  if (!normalized) return []
  const lines = normalized.split('\n')
  if (lines.length > 0 && lines[lines.length - 1] === '') {
    lines.pop()
  }
  return lines
}

function buildLcsTable(before: string[], after: string[]): number[][] {
  const rows = before.length + 1
  const cols = after.length + 1
  const dp: number[][] = Array.from({ length: rows }, () => new Array<number>(cols).fill(0))

  for (let i = before.length - 1; i >= 0; i -= 1) {
    for (let j = after.length - 1; j >= 0; j -= 1) {
      dp[i][j] =
        before[i] === after[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1])
    }
  }
  return dp
}

function traceDiffLines(before: string[], after: string[]): YamlDiffLine[] {
  if (before.length === 0) {
    return after.map((text, idx) => ({
      type: 'add',
      oldLine: null,
      newLine: idx + 1,
      text,
    }))
  }
  if (after.length === 0) {
    return before.map((text, idx) => ({
      type: 'remove',
      oldLine: idx + 1,
      newLine: null,
      text,
    }))
  }

  const dp = buildLcsTable(before, after)
  const result: YamlDiffLine[] = []
  let i = 0
  let j = 0

  while (i < before.length && j < after.length) {
    if (before[i] === after[j]) {
      result.push({ type: 'context', oldLine: i + 1, newLine: j + 1, text: before[i] })
      i += 1
      j += 1
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      result.push({ type: 'remove', oldLine: i + 1, newLine: null, text: before[i] })
      i += 1
    } else {
      result.push({ type: 'add', oldLine: null, newLine: j + 1, text: after[j] })
      j += 1
    }
  }

  while (i < before.length) {
    result.push({ type: 'remove', oldLine: i + 1, newLine: null, text: before[i] })
    i += 1
  }
  while (j < after.length) {
    result.push({ type: 'add', oldLine: null, newLine: j + 1, text: after[j] })
    j += 1
  }

  return result
}

function buildVisibilityMask(lines: YamlDiffLine[], contextRadius: number): boolean[] | null {
  const changedIndexes: number[] = []
  for (let i = 0; i < lines.length; i += 1) {
    if (lines[i].type !== 'context') changedIndexes.push(i)
  }
  if (changedIndexes.length === 0) return null

  const visible = new Array<boolean>(lines.length).fill(false)
  for (const idx of changedIndexes) {
    const start = Math.max(0, idx - contextRadius)
    const end = Math.min(lines.length - 1, idx + contextRadius)
    for (let k = start; k <= end; k += 1) {
      visible[k] = true
    }
  }
  return visible
}

function appendVisibleLines(
  chunks: Array<
    | { kind: 'lines'; id: string; lines: YamlDiffLine[] }
    | { kind: 'folded'; id: string; lines: YamlDiffLine[] }
  >,
  slice: YamlDiffLine[],
  startOffset: number,
) {
  const prev = chunks[chunks.length - 1]
  if (prev?.kind === 'lines') {
    prev.lines.push(...slice)
    return
  }
  chunks.push({ kind: 'lines', id: `lines-${startOffset}`, lines: [...slice] })
}

function foldContextLines(lines: YamlDiffLine[], contextRadius: number): YamlDiffChunk[] {
  if (lines.length === 0) return []
  const visible = buildVisibilityMask(lines, contextRadius)
  if (!visible) return [{ kind: 'lines', id: 'lines-0', lines }]

  const chunks: Array<
    | { kind: 'lines'; id: string; lines: YamlDiffLine[] }
    | { kind: 'folded'; id: string; lines: YamlDiffLine[] }
  > = []
  let cursor = 0
  let foldCounter = 0

  while (cursor < lines.length) {
    const isVisible = visible[cursor]
    let next = cursor + 1
    while (next < lines.length && visible[next] === isVisible) {
      next += 1
    }
    const slice = lines.slice(cursor, next)
    if (isVisible || slice.length <= 2) {
      appendVisibleLines(chunks, slice, cursor)
    } else {
      foldCounter += 1
      chunks.push({ kind: 'folded', id: `fold-${foldCounter}-${cursor}`, lines: slice })
    }
    cursor = next
  }

  return chunks
}

export function computeYamlDiff(
  beforeText: string,
  afterText: string,
  contextRadius = 3,
): YamlDiffResult {
  const lines = traceDiffLines(splitLines(beforeText), splitLines(afterText))
  let additions = 0
  let deletions = 0
  for (const line of lines) {
    if (line.type === 'add') additions += 1
    if (line.type === 'remove') deletions += 1
  }
  const chunks = foldContextLines(lines, contextRadius)
  return { lines, chunks, additions, deletions }
}
