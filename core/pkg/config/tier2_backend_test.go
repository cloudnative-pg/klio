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

package config

import (
	"errors"
	"testing"
)

func TestTier2ConfigIsConfigured(t *testing.T) {
	tests := []struct {
		name   string
		config Tier2Config
		want   bool
	}{
		{"No backend", Tier2Config{}, false},
		{"S3 disabled", Tier2Config{S3: S3Configuration{Enabled: false, BucketName: "b"}}, false},
		{"S3 enabled", Tier2Config{S3: S3Configuration{Enabled: true}}, true},
		{"GCS disabled", Tier2Config{GCS: GCSConfiguration{Enabled: false, BucketName: "b"}}, false},
		{"GCS enabled", Tier2Config{GCS: GCSConfiguration{Enabled: true}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.IsConfigured(); got != tt.want {
				t.Errorf("IsConfigured() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTier2ConfigBackend(t *testing.T) {
	tests := []struct {
		name    string
		config  Tier2Config
		want    Tier2Backend
		wantErr error
	}{
		{"No backend", Tier2Config{}, Tier2BackendS3, nil},
		{"S3 enabled", Tier2Config{S3: S3Configuration{Enabled: true}}, Tier2BackendS3, nil},
		{"GCS enabled", Tier2Config{GCS: GCSConfiguration{Enabled: true}}, Tier2BackendGCS, nil},
		{
			"GCS configured but disabled",
			Tier2Config{GCS: GCSConfiguration{BucketName: "b"}},
			Tier2BackendS3,
			nil,
		},
		{
			"Both enabled",
			Tier2Config{S3: S3Configuration{Enabled: true}, GCS: GCSConfiguration{Enabled: true}},
			"",
			ErrMultipleTier2Backends,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.config.Backend()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Backend() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("Backend() = %q, want %q", got, tt.want)
			}
		})
	}
}
