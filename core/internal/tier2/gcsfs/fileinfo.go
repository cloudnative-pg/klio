/*
Copyright © contributors to CloudNativePG, established as
CloudNativePG a Series of LF Projects, LLC.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.

SPDX-License-Identifier: Apache-2.0
*/

package gcsfs

import (
	"io/fs"
	"path"
	"time"
)

const (
	// fileMode is the mode reported for the files: objects have none.
	fileMode fs.FileMode = 0o600

	// directoryMode is the mode reported for the directories.
	directoryMode = fs.ModeDir | 0o700
)

// fileInfo describes a file or a directory.
type fileInfo struct {
	name      string
	size      int64
	modTime   time.Time
	directory bool
}

// newFileInfo describes the file stored in the object with the passed name.
func newFileInfo(key string, size int64, modTime time.Time) *fileInfo {
	return &fileInfo{
		name:    path.Base(key),
		size:    size,
		modTime: modTime,
	}
}

// newDirectoryInfo describes the directory of the objects with the passed
// prefix.
func newDirectoryInfo(prefix string) *fileInfo {
	// path.Base drops the trailing separator, and names the root directory
	return &fileInfo{
		name:      path.Base(separator + prefix),
		directory: true,
	}
}

// Name implements os.FileInfo.
func (i *fileInfo) Name() string {
	return i.name
}

// Size implements os.FileInfo.
func (i *fileInfo) Size() int64 {
	return i.size
}

// Mode implements os.FileInfo.
func (i *fileInfo) Mode() fs.FileMode {
	if i.directory {
		return directoryMode
	}

	return fileMode
}

// ModTime implements os.FileInfo.
func (i *fileInfo) ModTime() time.Time {
	return i.modTime
}

// IsDir implements os.FileInfo.
func (i *fileInfo) IsDir() bool {
	return i.directory
}

// Sys implements os.FileInfo.
//
//nolint:ireturn // the interface is the one of os.FileInfo.
func (*fileInfo) Sys() any {
	return nil
}
