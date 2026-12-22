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
	"testing"

	"github.com/cloudnative-pg/klio/core/pkg/config"
)

func TestNewBackendSelectsS3(t *testing.T) {
	cfg := &config.Tier2Config{S3: config.S3Configuration{BucketName: "test-bucket"}}

	backend, err := NewBackend(cfg)
	if err != nil {
		t.Fatalf("NewBackend() error = %v, want nil", err)
	}

	s3, ok := backend.(*s3Backend)
	if !ok {
		t.Fatalf("NewBackend() = %T, want *s3Backend", backend)
	}

	if s3.cfg != cfg.S3 {
		t.Error("NewBackend() did not keep the S3 configuration it was given")
	}
}
