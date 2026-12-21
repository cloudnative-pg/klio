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

package tier2

import (
	"context"
	"testing"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/pkg/config"
)

func TestS3BackendDirectoryLayout(t *testing.T) {
	tests := []struct {
		name     string
		prefix   string
		connect  func(context.Context, Backend) (afero.Fs, error)
		wantPath string
	}{
		{"Base with prefix", "test-prefix", ConnectBase, "test-prefix/base/file"},
		{"WAL with prefix", "test-prefix", ConnectWAL, "test-prefix/wals/file"},
		{"Base without prefix", "", ConnectBase, "base/file"},
		{"WAL without prefix", "", ConnectWAL, "wals/file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend := &s3Backend{cfg: config.S3Configuration{
				BucketName: "test-bucket",
				Region:     "us-east-1",
				Prefix:     tt.prefix,
			}}

			fs, err := tt.connect(context.Background(), backend)
			if err != nil {
				t.Fatalf("connect error = %v, want nil", err)
			}

			basePathFs, ok := fs.(*afero.BasePathFs)
			if !ok {
				t.Fatalf("connect returned %T, want *afero.BasePathFs", fs)
			}

			got, err := basePathFs.RealPath("file")
			if err != nil {
				t.Fatalf("RealPath() error = %v, want nil", err)
			}
			if got != tt.wantPath {
				t.Errorf("RealPath() = %q, want %q", got, tt.wantPath)
			}
		})
	}
}
