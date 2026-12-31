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

package kopia

import (
	"slices"
	"testing"
)

func newTestGCSRepoOpts() GCSRepoOpts {
	return GCSRepoOpts{
		CommonRepoOpts: CommonRepoOpts{
			EncryptionPassword: "encryption-password",
			CacheDirectory:     "/cache",
		},
		BucketName: "my-bucket",
		Prefix:     "backups",
	}
}

func TestBuildInitializeGCSArgs(t *testing.T) {
	want := []string{
		"repository", "create", "gcs",
		"--create-only",
		"--bucket=my-bucket",
		"--cache-directory=/cache",
		"--prefix=backups/base/",
		"--disable-file-logging",
	}

	if got := buildInitializeGCSArgs(newTestGCSRepoOpts()); !slices.Equal(got, want) {
		t.Errorf("buildInitializeGCSArgs() = %v, want %v", got, want)
	}
}

func TestBuildConnectGCSArgs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*GCSRepoOpts)
		want   []string
	}{
		{
			name: "defaults",
			want: []string{
				"repository", "connect", "gcs",
				"--config-file=/etc/kopia/config",
				"--override-username=klio",
				"--override-hostname=klio",
				"--bucket=my-bucket",
				"--cache-directory=/cache",
				"--prefix=backups/base/",
				"--disable-file-logging",
			},
		},
		{
			name: "read-only with persisted credentials and a key file",
			mutate: func(o *GCSRepoOpts) {
				o.ReadOnly = true
				o.PersistCredentials = true
				o.KeyFile = "/keys/key.json"
			},
			want: []string{
				"repository", "connect", "gcs",
				"--config-file=/etc/kopia/config",
				"--override-username=klio",
				"--override-hostname=klio",
				"--persist-credentials",
				"--readonly",
				"--bucket=my-bucket",
				"--cache-directory=/cache",
				"--prefix=backups/base/",
				"--disable-file-logging",
				"--credentials-file=/keys/key.json",
			},
		},
		{
			name:   "without prefix",
			mutate: func(o *GCSRepoOpts) { o.Prefix = "" },
			want: []string{
				"repository", "connect", "gcs",
				"--config-file=/etc/kopia/config",
				"--override-username=klio",
				"--override-hostname=klio",
				"--bucket=my-bucket",
				"--cache-directory=/cache",
				"--prefix=base/",
				"--disable-file-logging",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := newTestGCSRepoOpts()
			if tc.mutate != nil {
				tc.mutate(&opts)
			}

			if got := buildConnectGCSArgs("/etc/kopia/config", opts); !slices.Equal(got, tc.want) {
				t.Errorf("buildConnectGCSArgs() = %v, want %v", got, tc.want)
			}
		})
	}
}

// The encryption password and the key must stay out of the command line,
// which is logged.
func TestGCSArgsDoNotCarrySecrets(t *testing.T) {
	opts := newTestGCSRepoOpts()
	opts.KeyFile = "/keys/key.json"

	args := slices.Concat(buildInitializeGCSArgs(opts), buildConnectGCSArgs("/etc/kopia/config", opts))
	for _, arg := range args {
		if arg == opts.EncryptionPassword || slices.Contains([]string{"--password", "--embed-credentials"}, arg) {
			t.Errorf("unexpected argument %q in %v", arg, args)
		}
	}

	wantEnv := []string{
		"KOPIA_LOG_DIR=/cache",
		"KOPIA_PASSWORD=encryption-password",
		"KOPIA_CHECK_FOR_UPDATES=false",
	}
	if got := getCommonGCSEnv(opts); !slices.Equal(got, wantEnv) {
		t.Errorf("getCommonGCSEnv() = %v, want %v", got, wantEnv)
	}
}
