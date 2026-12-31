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

package repository

import (
	"testing"

	"github.com/spf13/afero"
)

// testFilesystem is a kind of filesystem that can hold a WAL repository.
type testFilesystem struct {
	name string

	// create returns a new, empty filesystem.
	create func(t *testing.T) afero.Fs
}

// testFilesystems returns the kinds of filesystem the WAL repository is
// tested on: a local one, as in tier 1.
func testFilesystems() []testFilesystem {
	return []testFilesystem{
		{name: "local", create: newLocalTestFs},
	}
}

// newLocalTestFs creates a filesystem working in memory, behaving as a local
// one.
func newLocalTestFs(*testing.T) afero.Fs {
	return afero.NewMemMapFs()
}
