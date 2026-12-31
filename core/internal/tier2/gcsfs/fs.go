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
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cloud.google.com/go/storage"
	"github.com/spf13/afero"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
)

const (
	// fsName is the name of this filesystem.
	fsName = "gcsfs"

	// separator separates the directories in the name of an object.
	separator = "/"
)

// Fs is an afero.Fs storing the files as the objects of a bucket.
type Fs struct {
	// ctx is used by every operation: the afero interfaces have no context.
	ctx context.Context //nolint:containedctx

	bucket *storage.BucketHandle
}

// New creates a filesystem over the passed bucket. The context is used by
// every operation of the filesystem and of the files it opens.
func New(ctx context.Context, bucket *storage.BucketHandle) *Fs {
	return &Fs{
		ctx:    ctx,
		bucket: bucket,
	}
}

// Name implements afero.Fs.
func (*Fs) Name() string {
	return fsName
}

// Create implements afero.Fs. The file is opened for writing only.
//
//nolint:ireturn // the interface is the one of afero.Fs.
func (fs *Fs) Create(name string) (afero.File, error) {
	return fs.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0)
}

// Mkdir implements afero.Fs. It does nothing: a directory exists as long as
// an object lives under it.
func (*Fs) Mkdir(string, os.FileMode) error {
	return nil
}

// MkdirAll implements afero.Fs. It does nothing: a directory exists as long
// as an object lives under it.
func (*Fs) MkdirAll(string, os.FileMode) error {
	return nil
}

// Open implements afero.Fs.
//
//nolint:ireturn // the interface is the one of afero.Fs.
func (fs *Fs) Open(name string) (afero.File, error) {
	return fs.OpenFile(name, os.O_RDONLY, 0)
}

// OpenFile implements afero.Fs. A file is opened either for reading or for
// writing: os.O_RDWR and os.O_APPEND are not supported, because an object
// cannot be modified in place.
//
//nolint:ireturn // the interface is the one of afero.Fs.
func (fs *Fs) OpenFile(name string, flag int, _ os.FileMode) (afero.File, error) {
	if flag&(os.O_RDWR|os.O_APPEND) != 0 {
		return nil, &os.PathError{Op: opOpen, Path: name, Err: errors.ErrUnsupported}
	}

	key := objectName(name)

	var (
		file afero.File
		err  error
	)
	if flag&(os.O_WRONLY|os.O_CREATE) != 0 {
		file, err = fs.openWriter(name, key, flag)
	} else {
		file, err = fs.openReader(name, key)
	}
	if err != nil {
		return nil, &os.PathError{Op: opOpen, Path: name, Err: err}
	}

	return file, nil
}

// Remove implements afero.Fs. A directory can be removed only when it is
// empty.
func (fs *Fs) Remove(name string) error {
	if err := fs.remove(objectName(name)); err != nil {
		return &os.PathError{Op: opRemove, Path: name, Err: err}
	}

	return nil
}

// RemoveAll implements afero.Fs. It is not supported: nothing in Klio removes
// a whole tree from the tier 2 storage.
func (*Fs) RemoveAll(name string) error {
	return &os.PathError{Op: opRemoveAll, Path: name, Err: errors.ErrUnsupported}
}

// Rename implements afero.Fs. Only files can be renamed. The object is
// copied and then deleted, so the operation is not atomic: when it fails
// half way both names exist.
func (fs *Fs) Rename(oldname, newname string) error {
	oldKey, newKey := objectName(oldname), objectName(newname)

	err := fs.rename(oldKey, newKey)
	if err != nil {
		return &os.LinkError{Op: opRename, Old: oldname, New: newname, Err: err}
	}

	return nil
}

// Stat implements afero.Fs.
func (fs *Fs) Stat(name string) (os.FileInfo, error) {
	info, err := fs.stat(objectName(name))
	if err != nil {
		return nil, &os.PathError{Op: opStat, Path: name, Err: err}
	}

	return info, nil
}

// Chmod implements afero.Fs. It is not supported.
func (*Fs) Chmod(name string, _ os.FileMode) error {
	return &os.PathError{Op: opChmod, Path: name, Err: errors.ErrUnsupported}
}

// Chown implements afero.Fs. It is not supported.
func (*Fs) Chown(name string, _, _ int) error {
	return &os.PathError{Op: opChown, Path: name, Err: errors.ErrUnsupported}
}

// Chtimes implements afero.Fs. It is not supported.
func (*Fs) Chtimes(name string, _, _ time.Time) error {
	return &os.PathError{Op: opChtimes, Path: name, Err: errors.ErrUnsupported}
}

// openWriter opens a file for writing. Nothing is sent to the bucket until
// the content is written.
func (fs *Fs) openWriter(name, key string, flag int) (*writeFile, error) {
	if key == "" {
		return nil, syscall.EISDIR
	}

	object := fs.bucket.Object(key)
	if flag&os.O_EXCL != 0 {
		object = object.If(storage.Conditions{DoesNotExist: true})
	}

	// The context is cancelled to abandon the upload
	ctx, cancel := context.WithCancel(fs.ctx)

	return &writeFile{
		name:   name,
		writer: object.NewWriter(ctx),
		cancel: cancel,
	}, nil
}

// openReader opens a file for reading, or a directory for listing. A single
// request tells whether the file exists and starts its download.
//
//nolint:ireturn // a file or a directory, depending on what the name is.
func (fs *Fs) openReader(name, key string) (afero.File, error) {
	if key != "" {
		object := fs.bucket.Object(key)

		reader, err := object.NewReader(fs.ctx)
		if err == nil {
			return &readFile{
				name: name,
				ctx:  fs.ctx,
				// The file is read from the generation that was opened,
				// even when the object is replaced in the meantime
				object: object.Generation(reader.Attrs.Generation),
				info:   newFileInfo(key, reader.Attrs.Size, reader.Attrs.LastModified),
				reader: reader,
			}, nil
		}
		if !isNotExist(err) {
			return nil, err
		}
	}

	isDirectory, err := fs.isDirectory(key)
	if err != nil {
		return nil, err
	}
	if !isDirectory {
		return nil, os.ErrNotExist
	}

	return &dirFile{name: name, fs: fs, key: key}, nil
}

func (fs *Fs) remove(key string) error {
	if key == "" {
		return errors.ErrUnsupported
	}

	if err := fs.bucket.Object(key).Delete(fs.ctx); !isNotExist(err) {
		return err
	}

	// This is not a file. A directory has nothing to remove, unless
	// another tool stored an empty object to make it visible.
	prefix := directoryPrefix(key)
	query := &storage.Query{Prefix: prefix}
	if err := query.SetAttrSelection([]string{attrName}); err != nil {
		return err
	}

	hasPlaceholder := false
	objects := fs.bucket.Objects(fs.ctx, query)
	for {
		attrs, err := objects.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return err
		}

		if attrs.Name != prefix {
			return syscall.ENOTEMPTY
		}
		hasPlaceholder = true
	}

	if !hasPlaceholder {
		return os.ErrNotExist
	}

	return fs.bucket.Object(prefix).Delete(fs.ctx)
}

func (fs *Fs) rename(oldKey, newKey string) error {
	if oldKey == "" || newKey == "" {
		return errors.ErrUnsupported
	}

	source := fs.bucket.Object(oldKey)
	if oldKey == newKey {
		_, err := source.Attrs(fs.ctx)
		return notExistError(err)
	}

	if _, err := fs.bucket.Object(newKey).CopierFrom(source).Run(fs.ctx); err != nil {
		return notExistError(err)
	}

	return notExistError(source.Delete(fs.ctx))
}

func (fs *Fs) stat(key string) (*fileInfo, error) {
	if key != "" {
		attrs, err := fs.bucket.Object(key).Attrs(fs.ctx)
		if err == nil {
			return newFileInfo(key, attrs.Size, attrs.Updated), nil
		}
		if !isNotExist(err) {
			return nil, err
		}
	}

	isDirectory, err := fs.isDirectory(key)
	if err != nil {
		return nil, err
	}
	if !isDirectory {
		return nil, os.ErrNotExist
	}

	return newDirectoryInfo(key), nil
}

// isDirectory tells whether an object lives under the directory with the
// passed name. The root directory always exists.
func (fs *Fs) isDirectory(key string) (bool, error) {
	if key == "" {
		return true, nil
	}

	query := &storage.Query{Prefix: directoryPrefix(key)}
	if err := query.SetAttrSelection([]string{attrName}); err != nil {
		return false, err
	}

	objects := fs.bucket.Objects(fs.ctx, query)
	objects.PageInfo().MaxSize = 1

	_, err := objects.Next()
	if errors.Is(err, iterator.Done) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return true, nil
}

// objectName converts the name of a file to the name of its object. The
// root directory has an empty name.
func objectName(name string) string {
	return strings.TrimPrefix(path.Clean(separator+filepath.ToSlash(name)), separator)
}

// directoryPrefix returns the prefix shared by the objects of a directory.
func directoryPrefix(key string) string {
	if key == "" {
		return ""
	}

	return key + separator
}

// isNotExist tells whether the error reports a missing object.
func isNotExist(err error) bool {
	if errors.Is(err, storage.ErrObjectNotExist) {
		return true
	}

	var apiError *googleapi.Error

	return errors.As(err, &apiError) && apiError.Code == http.StatusNotFound
}

// notExistError replaces the error of a missing object with os.ErrNotExist.
func notExistError(err error) error {
	if isNotExist(err) {
		return os.ErrNotExist
	}

	return err
}
