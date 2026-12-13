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

import { describe, expect, it } from 'vitest'
import { pickText, translate, translateText } from './index'

describe('i18n helpers', () => {
  it('translates keyed messages in both locales', () => {
    expect(translate('zh-CN', 'published')).toBeTruthy()
    expect(translate('en-US', 'published')).toBeTruthy()
    expect(translate('zh-CN', 'published')).not.toBe(translate('en-US', 'published'))
  })

  it('translates inline labels and falls back to the input text when unmapped', () => {
    expect(translateText('zh-CN', 'Overview')).toBe('总览')
    expect(translateText('en-US', '总览')).toBe('Overview')
    expect(translateText('en-US', 'Unmapped Label')).toBe('Unmapped Label')
  })

  it('selects localized copy via pickText', () => {
    expect(pickText('zh-CN', '中文', 'English')).toBe('中文')
    expect(pickText('en-US', '中文', 'English')).toBe('English')
  })
})
