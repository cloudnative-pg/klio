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
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"syscall"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
)

// The operations reported in the errors.
const (
	opChmod     = "chmod"
	opChown     = "chown"
	opChtimes   = "chtimes"
	opClose     = "close"
	opOpen      = "open"
	opRead      = "read"
	opReaddir   = "readdir"
	opRemove    = "remove"
	opRemoveAll = "removeall"
	opRename    = "rename"
	opSeek      = "seek"
	opStat      = "stat"
	opTruncate  = "truncate"
	opWrite     = "write"
)

// The attributes of the objects requested when listing a bucket.
const (
	attrName    = "Name"
	attrSize    = "Size"
	attrUpdated = "Updated"
)

// readFile is a file opened for reading.
type readFile struct {
	name string

	// ctx is used by every read: afero.File has no context.
	ctx context.Context //nolint:containedctx

	// object is the generation of the object that was opened.
	object *storage.ObjectHandle
	info   *fileInfo

	// reader downloads the object from offset. It is nil after a seek,
	// until the next read.
	reader io.ReadCloser
	offset int64
	closed bool
}

// Name implements afero.File.
func (f *readFile) Name() string {
	return f.name
}

// Stat implements afero.File.
func (f *readFile) Stat() (os.FileInfo, error) {
	return f.info, nil
}

// Read implements afero.File.
func (f *readFile) Read(p []byte) (int, error) {
	if f.closed {
		return 0, &os.PathError{Op: opRead, Path: f.name, Err: os.ErrClosed}
	}

	if f.reader == nil {
		if f.offset >= f.info.size {
			return 0, io.EOF
		}

		reader, err := f.object.NewRangeReader(f.ctx, f.offset, -1)
		if err != nil {
			return 0, &os.PathError{Op: opRead, Path: f.name, Err: notExistError(err)}
		}
		f.reader = reader
	}

	n, err := f.reader.Read(p)
	f.offset += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		err = &os.PathError{Op: opRead, Path: f.name, Err: err}
	}

	return n, err
}

// ReadAt implements afero.File.
func (f *readFile) ReadAt(p []byte, offset int64) (int, error) {
	if f.closed {
		return 0, &os.PathError{Op: opRead, Path: f.name, Err: os.ErrClosed}
	}
	if offset < 0 {
		return 0, &os.PathError{Op: opRead, Path: f.name, Err: syscall.EINVAL}
	}
	if len(p) == 0 {
		return 0, nil
	}
	if offset >= f.info.size {
		return 0, io.EOF
	}

	reader, err := f.object.NewRangeReader(f.ctx, offset, int64(len(p)))
	if err != nil {
		return 0, &os.PathError{Op: opRead, Path: f.name, Err: notExistError(err)}
	}
	defer func() {
		_ = reader.Close()
	}()

	n, err := io.ReadFull(reader, p)
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		// The file ends before the buffer is full
		err = io.EOF
	case err != nil:
		err = &os.PathError{Op: opRead, Path: f.name, Err: err}
	}

	return n, err
}

// Seek implements afero.File. The download restarts from the new offset at
// the next read.
func (f *readFile) Seek(offset int64, whence int) (int64, error) {
	if f.closed {
		return 0, &os.PathError{Op: opSeek, Path: f.name, Err: os.ErrClosed}
	}

	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += f.offset
	case io.SeekEnd:
		offset += f.info.size
	default:
		return 0, &os.PathError{Op: opSeek, Path: f.name, Err: syscall.EINVAL}
	}
	if offset < 0 {
		return 0, &os.PathError{Op: opSeek, Path: f.name, Err: syscall.EINVAL}
	}

	if offset != f.offset {
		f.closeReader()
		f.offset = offset
	}

	return offset, nil
}

// Close implements afero.File.
func (f *readFile) Close() error {
	if f.closed {
		return &os.PathError{Op: opClose, Path: f.name, Err: os.ErrClosed}
	}
	f.closed = true
	f.closeReader()

	return nil
}

// Sync implements afero.File.
func (*readFile) Sync() error {
	return nil
}

// Readdir implements afero.File.
func (f *readFile) Readdir(int) ([]os.FileInfo, error) {
	return nil, &os.PathError{Op: opReaddir, Path: f.name, Err: syscall.ENOTDIR}
}

// Readdirnames implements afero.File.
func (f *readFile) Readdirnames(int) ([]string, error) {
	return nil, &os.PathError{Op: opReaddir, Path: f.name, Err: syscall.ENOTDIR}
}

// Write implements afero.File.
func (f *readFile) Write([]byte) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: syscall.EBADF}
}

// WriteAt implements afero.File.
func (f *readFile) WriteAt([]byte, int64) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: syscall.EBADF}
}

// WriteString implements afero.File.
func (f *readFile) WriteString(string) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: syscall.EBADF}
}

// Truncate implements afero.File.
func (f *readFile) Truncate(int64) error {
	return &os.PathError{Op: opTruncate, Path: f.name, Err: syscall.EBADF}
}

func (f *readFile) closeReader() {
	if f.reader == nil {
		return
	}

	// Nothing was written, so there is nothing to report
	_ = f.reader.Close()
	f.reader = nil
}

// writeFile is a file opened for writing. Its content is uploaded while it
// is written, and the object is stored when the file is closed.
type writeFile struct {
	name string

	writer *storage.Writer

	// cancel abandons the upload.
	cancel context.CancelFunc

	// written is the number of bytes accepted so far.
	written int64

	// err is the first error of a write. The file cannot be stored after it.
	err    error
	closed bool
}

// Name implements afero.File.
func (f *writeFile) Name() string {
	return f.name
}

// Stat implements afero.File. It describes what has been written so far.
func (f *writeFile) Stat() (os.FileInfo, error) {
	return newFileInfo(objectName(f.name), f.written, time.Time{}), nil
}

// Write implements afero.File.
func (f *writeFile) Write(p []byte) (int, error) {
	if f.closed {
		return 0, &os.PathError{Op: opWrite, Path: f.name, Err: os.ErrClosed}
	}
	if f.err != nil {
		return 0, f.err
	}

	n, err := f.writer.Write(p)
	f.written += int64(n)
	if err != nil {
		f.err = &os.PathError{Op: opWrite, Path: f.name, Err: uploadError(err)}
	}

	return n, f.err
}

// WriteString implements afero.File.
func (f *writeFile) WriteString(s string) (int, error) {
	return f.Write([]byte(s))
}

// Sync implements afero.File. It does nothing: the object is stored when the
// file is closed.
func (*writeFile) Sync() error {
	return nil
}

// Close implements afero.File. It completes the upload and reports its
// failure. When a write failed the upload is abandoned, so that an incomplete
// file is never stored.
func (f *writeFile) Close() error {
	if f.closed {
		return &os.PathError{Op: opClose, Path: f.name, Err: os.ErrClosed}
	}
	f.closed = true
	defer f.cancel()

	if f.err != nil {
		f.cancel()
		_ = f.writer.Close()

		return f.err
	}

	if err := f.writer.Close(); err != nil {
		return &os.PathError{Op: opClose, Path: f.name, Err: uploadError(err)}
	}

	return nil
}

// WriteAt implements afero.File. It is not supported: a file is written
// sequentially.
func (f *writeFile) WriteAt([]byte, int64) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: errors.ErrUnsupported}
}

// Truncate implements afero.File. It is not supported.
func (f *writeFile) Truncate(int64) error {
	return &os.PathError{Op: opTruncate, Path: f.name, Err: errors.ErrUnsupported}
}

// Seek implements afero.File. It is not supported: a file is written
// sequentially.
func (f *writeFile) Seek(int64, int) (int64, error) {
	return 0, &os.PathError{Op: opSeek, Path: f.name, Err: errors.ErrUnsupported}
}

// Read implements afero.File.
func (f *writeFile) Read([]byte) (int, error) {
	return 0, &os.PathError{Op: opRead, Path: f.name, Err: syscall.EBADF}
}

// ReadAt implements afero.File.
func (f *writeFile) ReadAt([]byte, int64) (int, error) {
	return 0, &os.PathError{Op: opRead, Path: f.name, Err: syscall.EBADF}
}

// Readdir implements afero.File.
func (f *writeFile) Readdir(int) ([]os.FileInfo, error) {
	return nil, &os.PathError{Op: opReaddir, Path: f.name, Err: syscall.ENOTDIR}
}

// Readdirnames implements afero.File.
func (f *writeFile) Readdirnames(int) ([]string, error) {
	return nil, &os.PathError{Op: opReaddir, Path: f.name, Err: syscall.ENOTDIR}
}

// uploadError replaces the error of an upload that found the file it was
// asked not to replace (os.O_EXCL) with os.ErrExist.
func uploadError(err error) error {
	var apiError *googleapi.Error
	if errors.As(err, &apiError) && apiError.Code == http.StatusPreconditionFailed {
		return os.ErrExist
	}

	return err
}

// dirFile is a directory opened for listing.
type dirFile struct {
	name string
	fs   *Fs
	key  string

	// objects lists the directory. It is created by the first listing and
	// kept, so that the following ones continue from where it stopped.
	objects *storage.ObjectIterator
	closed  bool
}

// Name implements afero.File.
func (f *dirFile) Name() string {
	return f.name
}

// Stat implements afero.File.
func (f *dirFile) Stat() (os.FileInfo, error) {
	return newDirectoryInfo(f.key), nil
}

// Readdir implements afero.File. As for os.File, a positive count returns at
// most that many entries, and io.EOF when none is left; otherwise every
// remaining entry is returned.
func (f *dirFile) Readdir(count int) ([]os.FileInfo, error) {
	if f.closed {
		return nil, &os.PathError{Op: opReaddir, Path: f.name, Err: os.ErrClosed}
	}

	entries, err := f.readEntries(count)
	if err != nil {
		return entries, &os.PathError{Op: opReaddir, Path: f.name, Err: err}
	}

	if count > 0 && len(entries) == 0 {
		return nil, io.EOF
	}

	return entries, nil
}

// Readdirnames implements afero.File.
func (f *dirFile) Readdirnames(count int) ([]string, error) {
	entries, err := f.Readdir(count)

	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}

	return names, err
}

// Close implements afero.File.
func (f *dirFile) Close() error {
	if f.closed {
		return &os.PathError{Op: opClose, Path: f.name, Err: os.ErrClosed}
	}
	f.closed = true

	return nil
}

// Sync implements afero.File.
func (*dirFile) Sync() error {
	return nil
}

// Read implements afero.File.
func (f *dirFile) Read([]byte) (int, error) {
	return 0, &os.PathError{Op: opRead, Path: f.name, Err: syscall.EISDIR}
}

// ReadAt implements afero.File.
func (f *dirFile) ReadAt([]byte, int64) (int, error) {
	return 0, &os.PathError{Op: opRead, Path: f.name, Err: syscall.EISDIR}
}

// Seek implements afero.File.
func (f *dirFile) Seek(int64, int) (int64, error) {
	return 0, &os.PathError{Op: opSeek, Path: f.name, Err: syscall.EISDIR}
}

// Write implements afero.File.
func (f *dirFile) Write([]byte) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: syscall.EISDIR}
}

// WriteAt implements afero.File.
func (f *dirFile) WriteAt([]byte, int64) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: syscall.EISDIR}
}

// WriteString implements afero.File.
func (f *dirFile) WriteString(string) (int, error) {
	return 0, &os.PathError{Op: opWrite, Path: f.name, Err: syscall.EISDIR}
}

// Truncate implements afero.File.
func (f *dirFile) Truncate(int64) error {
	return &os.PathError{Op: opTruncate, Path: f.name, Err: syscall.EISDIR}
}

// readEntries returns the next entries of the directory: at most count of
// them when it is positive, all of them otherwise.
func (f *dirFile) readEntries(count int) ([]os.FileInfo, error) {
	if f.objects == nil {
		query := &storage.Query{Prefix: directoryPrefix(f.key), Delimiter: separator}
		if err := query.SetAttrSelection([]string{attrName, attrSize, attrUpdated}); err != nil {
			return nil, err
		}
		f.objects = f.fs.bucket.Objects(f.fs.ctx, query)
	}

	var entries []os.FileInfo
	for count <= 0 || len(entries) < count {
		attrs, err := f.objects.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return entries, err
		}

		if entry := f.entry(attrs); entry != nil {
			entries = append(entries, entry)
		}
	}

	return entries, nil
}

// entry describes a result of the listing of the directory. It is nil for
// the empty object that some tools store to make the directory visible.
func (f *dirFile) entry(attrs *storage.ObjectAttrs) *fileInfo {
	switch {
	case attrs.Prefix != "":
		return newDirectoryInfo(attrs.Prefix)
	case attrs.Name == directoryPrefix(f.key):
		return nil
	default:
		return newFileInfo(attrs.Name, attrs.Size, attrs.Updated)
	}
}
