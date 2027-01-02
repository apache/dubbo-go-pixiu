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
	"os"
	"path/filepath"
	"sync"
	"time"
)

import (
	"github.com/apache/dubbo-go-pixiu/pkg/common/constant"
	"github.com/apache/dubbo-go-pixiu/pkg/logger"
)

// access log config, enable default value true, outputpath default value console
// AccessLogConfig access log will out put into console
type AccessLogConfig struct {
	OutPutPath string `yaml:"outPutPath" json:"outPutPath" mapstructure:"outPutPath" default:"console"`
}

// AccessLogWriter access log chan
type AccessLogWriter struct {
	AccessLogDataChan chan AccessLogData
}

// AccessLogData access log data
type AccessLogData struct {
	AccessLogMsg    string
	AccessLogConfig AccessLogConfig
}

// Writer writer msg into chan
func (alw *AccessLogWriter) Writer(accessLogData AccessLogData) {
	select {
	case alw.AccessLogDataChan <- accessLogData:
		return
	default:
		logger.Warn("the channel is full and the access logIntoChannel data will be dropped")
		return
	}
}

// Write write log into out put path
func (alw *AccessLogWriter) Write() {
	go func() {
		for accessLogData := range alw.AccessLogDataChan {
			alw.writeLogToFile(accessLogData)
		}
	}()
}

// write log to file or console
func (alw *AccessLogWriter) writeLogToFile(ald AccessLogData) {
	alc := ald.AccessLogConfig
	alm := ald.AccessLogMsg
	if len(alc.OutPutPath) == 0 || alc.OutPutPath == constant.Console {
		logger.Info(alm)
		return
	}
	_ = WriteToFile(alm, alc.OutPutPath)
}

// writeFileMu keeps writers that share a file from rotating it twice, which
// would replace the previous day's log.
var writeFileMu sync.Mutex

// WriteToFile write message to access log file
func WriteToFile(accessLogMsg string, filePath string) error {
	writeFileMu.Lock()
	defer writeFileMu.Unlock()

	pd := filepath.Dir(filePath)
	if _, err := os.Stat(pd); err != nil {
		if os.IsExist(err) {
			logger.Warnf("can not open log dir: %s, %v", filePath, err)
		}
		err = os.MkdirAll(pd, os.ModePerm)
		if err != nil {
			logger.Warnf("can not create log dir: %s, %v", filePath, err)
			return err
		}
	}
	rotateByDay(filePath)
	logFile, err := os.OpenFile(filePath, os.O_CREATE|os.O_APPEND|os.O_RDWR, constant.LogFileMode)
	if err != nil {
		logger.Warnf("can not open the access log file: %s, %v", filePath, err)
		return err
	}
	defer logFile.Close()
	_, err = logFile.WriteString(accessLogMsg + "\n")
	if err != nil {
		logger.Warnf("can not write to access log file: %s, %v", filePath, err)
		return err
	}
	return nil
}

// rotateByDay renames the log file if it was last written on another day, so
// that the access log is split by days. For example, if the file was last
// written on 2020-03-04 and today is 2020-03-05, it is renamed and the next
// write creates a new file. If that fails, the current file stays in use. Links
// and devices, such as /dev/stdout, are never renamed.
func rotateByDay(filePath string) {
	fileInfo, err := os.Lstat(filePath)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Warnf("can not get the info of access log file: %s, %v", filePath, err)
		}
		return
	}
	if !fileInfo.Mode().IsRegular() {
		return
	}
	now := time.Now().Format(constant.FileDateFormat)
	if now == fileInfo.ModTime().Format(constant.FileDateFormat) {
		return
	}
	if err = os.Rename(filePath, filePath+"."+now); err != nil {
		logger.Warnf("can not rename access log file: %s, %v", filePath, err)
	}
}
