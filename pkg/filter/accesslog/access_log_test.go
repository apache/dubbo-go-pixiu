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

package accesslog

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

import (
	"github.com/stretchr/testify/assert"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/client"
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	filterapi "github.com/apache/dubbo-go-pixiu/pkg/common/extension/filter"
	contexthttp "github.com/apache/dubbo-go-pixiu/pkg/context/http"
	"github.com/apache/dubbo-go-pixiu/pkg/context/mock"
	"github.com/apache/dubbo-go-pixiu/pkg/logger"
)

var accessLogCostPattern = regexp.MustCompile(`cost time \[ ([0-9]+) \]`)

type stoppingDecodeFilter struct{}

func (stoppingDecodeFilter) Decode(*contexthttp.HttpContext) filterapi.FilterStatus {
	return filterapi.Stop
}

func TestAccessLog_Write_to_file(t *testing.T) {
	msg := "this is test msg"

	filePath := "dubbo-go-pixiu/logs/dubbo-go-access"
	accessLogWriter := &AccessLogWriter{AccessLogDataChan: make(chan AccessLogData, constant.LogDataBuffer)}
	accessLogWriter.Write()
	accessLogWriter.Writer(AccessLogData{AccessLogMsg: msg, AccessLogConfig: AccessLogConfig{OutPutPath: filePath}})
	time.Sleep(3e9)
	if _, err := os.Stat(filePath); err != nil {
		if os.IsNotExist(err) {
			logger.Warnf("can not create dir: %s, %v", filePath, err)
		}
	}
	assert.FileExists(t, filePath, nil)
}

func TestApply(t *testing.T) {
	filePath := "dubbo-go-pixiu/logs/dubbo-go-access"
	msg := "this is test msg"

	conf := &AccessLogConfig{OutPutPath: filePath}
	accessLogWriter := &AccessLogWriter{AccessLogDataChan: make(chan AccessLogData, constant.LogDataBuffer)}
	accessLogWriter.Write()

	f := &Filter{alw: accessLogWriter, conf: conf}

	request, _ := http.NewRequest("POST", "http://www.dubbogopixiu.com/mock/test?name=tc", bytes.NewReader([]byte("{\"id\":\"12345\"}")))
	ctx := mock.GetMockHTTPContext(request)
	ctx.TargetResp = client.NewUnaryResponse([]byte(msg))

	f.Decode(ctx)
	f.Encode(ctx)

	time.Sleep(3e9)
	if _, err := os.Stat(filePath); err != nil {
		if os.IsNotExist(err) {
			logger.Warnf("can not create dir: %s, %v", filePath, err)
		}
	}
	assert.FileExists(t, filePath, nil)
}

func TestEncodeWithoutDecodeReportsBoundedLatency(t *testing.T) {
	logData := make(chan AccessLogData, 1)
	factory := &FilterFactory{
		conf: &AccessLogConfig{},
		alw:  &AccessLogWriter{AccessLogDataChan: logData},
	}
	chain := filterapi.NewDefaultFilterChain()
	chain.AppendDecodeFilters(stoppingDecodeFilter{})

	request, err := http.NewRequest(http.MethodGet, "http://www.dubbogopixiu.com/blocked", nil)
	assert.NoError(t, err)
	ctx := mock.GetMockHTTPContext(request)
	ctx.TargetResp = client.NewUnaryResponse([]byte("blocked"))

	assert.NoError(t, factory.PrepareFilterChain(ctx, chain))
	chain.OnDecode(ctx)
	chain.OnEncode(ctx)

	var entry AccessLogData
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case entry = <-logData:
	case <-timer.C:
		t.Fatal("timed out waiting for access-log entry")
	}

	matches := accessLogCostPattern.FindStringSubmatch(entry.AccessLogMsg)
	if assert.Len(t, matches, 2) {
		latency, parseErr := strconv.ParseInt(matches[1], 10, 64)
		if assert.NoError(t, parseErr) {
			assert.Less(t, time.Duration(latency), time.Minute)
		}
	}
}

func TestWriteToFileAcrossDays(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "access.log")
	assert.NoError(t, WriteToFile("yesterday", filePath))
	yesterday := time.Now().AddDate(0, 0, -1)
	assert.NoError(t, os.Chtimes(filePath, yesterday, yesterday))

	// Two listeners can log to the same file. Only one of them may rotate it.
	const writers = 20
	var wg sync.WaitGroup
	for range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, WriteToFile("today", filePath))
		}()
	}
	wg.Wait()

	current, err := os.ReadFile(filePath)
	assert.NoError(t, err)
	assert.Equal(t, strings.Repeat("today\n", writers), string(current))

	rotated, err := filepath.Glob(filePath + ".*")
	assert.NoError(t, err)
	if assert.Len(t, rotated, 1) {
		previous, readErr := os.ReadFile(rotated[0])
		assert.NoError(t, readErr)
		assert.Equal(t, "yesterday\n", string(previous))
	}
}

func TestWriteToFileKeepsLoggingWhenRotationFails(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "access.log")
	assert.NoError(t, WriteToFile("yesterday", filePath))
	yesterday := time.Now().AddDate(0, 0, -1)
	assert.NoError(t, os.Chtimes(filePath, yesterday, yesterday))
	// A directory in the way makes the rename fail.
	assert.NoError(t, os.Mkdir(filePath+"."+time.Now().Format(constant.FileDateFormat), os.ModePerm))

	assert.NoError(t, WriteToFile("today", filePath))

	content, err := os.ReadFile(filePath)
	assert.NoError(t, err)
	assert.Equal(t, "yesterday\ntoday\n", string(content))
}

func TestWriteToFileDoesNotRenameLink(t *testing.T) {
	target := filepath.Join(t.TempDir(), "access.log")
	assert.NoError(t, WriteToFile("yesterday", target))
	yesterday := time.Now().AddDate(0, 0, -1)
	assert.NoError(t, os.Chtimes(target, yesterday, yesterday))
	link := filepath.Join(t.TempDir(), "stdout")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("can not create a symbolic link: %v", err)
	}
	assert.NoError(t, WriteToFile("today", link))

	linked, err := os.Readlink(link)
	assert.NoError(t, err)
	assert.Equal(t, target, linked)
	content, err := os.ReadFile(target)
	assert.NoError(t, err)
	assert.Equal(t, "yesterday\ntoday\n", string(content))
}

func TestWriteToFileClosesFile(t *testing.T) {
	const fdDir = "/proc/self/fd"
	if _, err := os.Stat(fdDir); err != nil {
		t.Skipf("%s is not available", fdDir)
	}
	// Collecting an unreachable os.File closes it, which would hide a leak.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))

	filePath := filepath.Join(t.TempDir(), "access.log")
	for range 10 {
		assert.NoError(t, WriteToFile("msg", filePath))
	}

	fds, err := os.ReadDir(fdDir)
	assert.NoError(t, err)
	for _, fd := range fds {
		target, _ := os.Readlink(filepath.Join(fdDir, fd.Name()))
		assert.NotEqual(t, filePath, target, "access log file is still open")
	}
}
