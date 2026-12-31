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

// Package gcsfs implements an afero filesystem over a Google Cloud Storage
// bucket. It gives the WAL repository the few operations it needs from the
// tier 2 storage, with the semantics of an object store:
//
//   - a file is read or written sequentially, never both. A written file
//     becomes visible, as a whole, when it is closed: an upload that fails
//     or that is abandoned leaves nothing under the name of the file, and
//     the failure is reported by Close;
//   - a write always replaces the object, unless os.O_EXCL is given;
//   - there are no directories: a directory exists as long as an object
//     lives under it. Creating one does nothing, and it is gone with its
//     last file;
//   - renaming is a copy followed by a delete, so it is not atomic.
//
// A missing file or directory is always reported with os.ErrNotExist, and
// only then: any other failure of the service is returned as it is, so that
// it cannot be mistaken for a missing file.
//
// The afero project has a GCS filesystem of its own,
// github.com/spf13/afero/gcsfs. It is not used because it fails on the
// calls the WAL repository makes: with the current Google client it cannot
// create a file (os.O_CREATE fails on a missing object, and os.O_TRUNC
// tries to delete the object before creating it), it uploads an empty object before
// the content, and it keeps the files it opened in a map that is not safe
// for concurrent use.
package gcsfs
