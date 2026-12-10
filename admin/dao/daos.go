/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package dao

import (
	"errors"
)

// ErrSessionValidationNotImplemented means session validation is unavailable,
// rather than that the supplied credentials are invalid. Callers can use errors.Is.
var ErrSessionValidationNotImplemented = errors.New("GuestDao.CheckLogin: session validation is not implemented")

// GuestDao
type GuestDao interface {
	// Login login
	Login(username, password string) (bool, int)
	// EnsureUsernameUniqueIndex prevents duplicate usernames during concurrent registration.
	EnsureUsernameUniqueIndex() error
	// EnsureDefaultAdmin ensures the bootstrap administrator and migrates legacy roles once.
	EnsureDefaultAdmin(username, password string) error
	// Register creates an administrator account.
	Register(username, password string) error
	// CheckLogin validates the current session. Callers must handle errors,
	// including ErrSessionValidationNotImplemented, without accepting the session.
	CheckLogin() error
}

// UserDao
type UserDao interface {
	// EditPassword edit password
	EditPassword(oldPassword, newPassword, username string) (bool, error)
	// GetUserInfo get user info
	GetUserInfo(username string) (bool, any, error)
	// GetUserRole get user role
	GetUserRole(username string) (bool, any, error)
	// CheckUserIsAdmin check user is admin
	CheckUserIsAdmin(username string) (bool, error)
}
