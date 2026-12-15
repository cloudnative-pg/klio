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
	"slices"
	"testing"

	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// fakeBackend records the directories it is asked to connect to.
type fakeBackend struct {
	directories []string
}

func (f *fakeBackend) InitializeKopiaRepository(context.Context, kopia.CommonRepoOpts) error {
	return nil
}

func (f *fakeBackend) ConnectKopiaRepository(context.Context, string, kopia.CommonRepoOpts) error {
	return nil
}

func (f *fakeBackend) Connect(_ context.Context, directory string) (afero.Fs, error) {
	f.directories = append(f.directories, directory)
	return afero.NewMemMapFs(), nil
}

func TestConnectUsesGivenBackend(t *testing.T) {
	ctx := context.Background()
	backend := &fakeBackend{}

	if _, err := ConnectBase(ctx, backend); err != nil {
		t.Fatalf("ConnectBase() error = %v, want nil", err)
	}
	if _, err := ConnectWAL(ctx, backend); err != nil {
		t.Fatalf("ConnectWAL() error = %v, want nil", err)
	}

	want := []string{baseDirectory, walDirectory}
	if !slices.Equal(backend.directories, want) {
		t.Errorf("connected directories = %v, want %v", backend.directories, want)
	}
}

func TestConnectBase(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Tier2Config
	}{
		{
			name: "With explicit credentials",
			cfg: config.Tier2Config{
				//nolint:gosec // keys are examples and not an issue
				S3: config.S3Configuration{
					BucketName:      "test-bucket",
					Region:          "us-east-1",
					Prefix:          "test-prefix",
					AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
					SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
				},
			},
		},
		{
			name: "With IAM role",
			cfg: config.Tier2Config{
				S3: config.S3Configuration{
					BucketName: "test-bucket",
					Region:     "us-east-1",
					Prefix:     "test-prefix",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			fs, err := ConnectBase(ctx, &s3Backend{cfg: &tt.cfg})
			if err != nil {
				t.Fatalf("ConnectBase failed: %v", err)
			}

			if fs == nil {
				t.Fatal("Expected fs to be non-nil")
			}
		})
	}
}

func TestConnectWAL(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Tier2Config
	}{
		{
			name: "With explicit credentials",
			cfg: config.Tier2Config{
				//nolint:gosec // keys are examples and not an issue
				S3: config.S3Configuration{
					BucketName:      "test-bucket",
					Region:          "us-east-1",
					Prefix:          "test-prefix",
					AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
					SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
				},
			},
		},
		{
			name: "With IAM role",
			cfg: config.Tier2Config{
				S3: config.S3Configuration{
					BucketName: "test-bucket",
					Region:     "us-east-1",
					Prefix:     "test-prefix",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			fs, err := ConnectWAL(ctx, &s3Backend{cfg: &tt.cfg})
			if err != nil {
				t.Fatalf("ConnectWAL failed: %v", err)
			}

			if fs == nil {
				t.Fatal("Expected fs to be non-nil")
			}
		})
	}
}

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
			backend := &s3Backend{cfg: &config.Tier2Config{
				S3: config.S3Configuration{
					BucketName: "test-bucket",
					Region:     "us-east-1",
					Prefix:     tt.prefix,
				},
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
