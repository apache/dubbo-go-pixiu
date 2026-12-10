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

import React, { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Moon, Sun } from 'lucide-react'
import oakleafLogo from '../../assets/apache-oakleaf.svg'
import { usePreferences } from '../../app/preferences'
import { pickText } from '../../i18n'
import { login } from '../../services/auth-api'

export function Login() {
  const { theme, locale, toggleTheme, toggleLocale } = usePreferences()
  const isDark = theme === 'dark'
  const [user, setUser] = useState('admin')
  const [password, setPassword] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const nav = useNavigate()

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    if (!user || !password) {
      setError(pickText(locale, '请输入用户名和密码', 'Please enter a username and password'))
      return
    }
    setLoading(true)
    setError('')
    login(user, password)
      .then((data) => {
        localStorage.setItem('pixiu_session', JSON.stringify(data))
        nav('/gateway/overview', { replace: true })
      })
      .catch((err) => setError(err.message || pickText(locale, '登录失败', 'Login failed')))
      .finally(() => setLoading(false))
  }

  return (
    <div className={isDark ? 'login-page dark' : 'login-page'}>
      <div className="login-panel">
        <div className="login-controls">
          <button
            type="button"
            className="lang-btn"
            onClick={toggleLocale}
            title={pickText(locale, '切换为英文', 'Switch to Chinese')}
          >
            {locale === 'zh-CN' ? 'EN' : '中'}
          </button>
          <button
            type="button"
            className="icon-btn"
            onClick={toggleTheme}
            aria-label={
              isDark
                ? pickText(locale, '切换为浅色主题', 'Switch to light theme')
                : pickText(locale, '切换为深色主题', 'Switch to dark theme')
            }
          >
            {isDark ? <Sun size={16} /> : <Moon size={16} />}
          </button>
        </div>
        <div className="login-brand">
          <div className="brand-mark">
            <img src={oakleafLogo} alt="Apache Pixiu" />
          </div>
          <div>
            <strong>PIXIU</strong>
            <span>Gateway Admin</span>
          </div>
        </div>
        <div className="login-copy">
          <h1>{pickText(locale, '登录 Pixiu Admin', 'Sign in to Pixiu Admin')}</h1>
          <p>
            {pickText(
              locale,
              '管理 API 路由、集群、监听器与流量策略。',
              'Manage API routes, clusters, listeners, and traffic policies.',
            )}
          </p>
        </div>
        <form onSubmit={submit}>
          <label>
            {pickText(locale, '用户名', 'Username')}
            <input value={user} onChange={(e) => setUser(e.target.value)} autoComplete="username" />
          </label>
          <label>
            {pickText(locale, '密码', 'Password')}
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
            />
          </label>
          {error && (
            <div className="login-error" role="alert">
              {error}
            </div>
          )}
          <button type="submit" className="primary login-submit" disabled={loading}>
            {loading
              ? pickText(locale, '登录中…', 'Signing in…')
              : pickText(locale, '登录', 'Sign in')}
          </button>
        </form>
        <small className="login-hint">
          {pickText(
            locale,
            '默认账号：admin / pixiuadmin。登录后请在个人中心修改密码。',
            'Default account: admin / pixiuadmin. Change the password after signing in.',
          )}
        </small>
      </div>
    </div>
  )
}
