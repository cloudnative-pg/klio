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

package testconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPostgresImage(t *testing.T) {
	const fileImage = "example.com/postgresql:17"

	file := filepath.Join(t.TempDir(), "e2e-config.yaml")
	if err := os.WriteFile(file, []byte("postgresImage: "+fileImage+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		file   string
		envVar string
		want   string
	}{
		{name: "unset", file: "missing.yaml", want: ""},
		{name: "file", file: file, want: fileImage},
		{name: "env overrides file", file: file, envVar: "example.com/postgresql:18", want: "example.com/postgresql:18"},
		{name: "empty env keeps file", file: file, envVar: "", want: fileImage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envConfigFile, tc.file)
			t.Setenv(envPostgresImage, tc.envVar)

			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.PostgresImage != tc.want {
				t.Errorf("PostgresImage = %q, want %q", cfg.PostgresImage, tc.want)
			}
		})
	}
}
