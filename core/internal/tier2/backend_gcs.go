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
	"fmt"
	"os"
	"path"

	"cloud.google.com/go/storage"
	"github.com/spf13/afero"
	"google.golang.org/api/option"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/internal/tier2/gcsfs"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// gcsMaxAttempts is how many times a request to the bucket is tried before
// its failure is reported. The Google client retries the requests that are
// safe to repeat for as long as their context lives, which here is as long
// as the server: an outage would hang the WAL relay and the retention
// sweeper instead of failing them, to be tried again later.
const gcsMaxAttempts = 5

// gcsBackend is the tier 2 backend for Google Cloud Storage.
type gcsBackend struct {
	cfg config.GCSConfiguration

	// key is the content of the service account key file. It is read when
	// the backend is created, which is when the server starts. It is nil
	// when there is no key file. In that case, the Google client then looks
	// up the Application Default Credentials, which include the identity
	// attached to the pod.
	key []byte

	// clientOptions are additional options for the Google client. Tests
	// use them to reach a local server.
	clientOptions []option.ClientOption

	// retryOptions are additional options for the retries of the requests.
	// Tests use them not to wait between the attempts.
	retryOptions []storage.RetryOption
}

// newGCSBackend creates the Google Cloud Storage backend, reading the
// service account key file when one is configured.
func newGCSBackend(cfg config.GCSConfiguration) (*gcsBackend, error) {
	backend := &gcsBackend{cfg: cfg}

	if cfg.KeyFile != "" {
		key, err := os.ReadFile(cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("while reading the GCS key file: %w", err)
		}
		backend.key = key
	}

	return backend, nil
}

// InitializeKopiaRepository implements Backend.
func (b *gcsBackend) InitializeKopiaRepository(ctx context.Context, opts kopia.CommonRepoOpts) error {
	return kopia.InitializeGCS(ctx, b.kopiaOpts(opts))
}

// ConnectKopiaRepository implements Backend.
func (b *gcsBackend) ConnectKopiaRepository(
	ctx context.Context,
	configFileName string,
	opts kopia.CommonRepoOpts,
) error {
	return kopia.ConnectGCS(ctx, configFileName, b.kopiaOpts(opts))
}

// Connect implements Backend.
func (b *gcsBackend) Connect(ctx context.Context, directory string) (afero.Fs, error) {
	// The filesystem outlives this call: it must not stop working when
	// the context of the caller is cancelled.
	ctx = context.WithoutCancel(ctx)

	client, err := b.newClient(ctx)
	if err != nil {
		return nil, err
	}

	retryOptions := append([]storage.RetryOption{storage.WithMaxAttempts(gcsMaxAttempts)}, b.retryOptions...)
	bucket := client.Bucket(b.cfg.BucketName).Retryer(retryOptions...)

	return afero.NewBasePathFs(
		gcsfs.New(ctx, bucket),
		path.Join(b.cfg.Prefix, directory),
	), nil
}

// newClient creates a Google Cloud Storage client with the credentials of
// the backend.
func (b *gcsBackend) newClient(ctx context.Context) (*storage.Client, error) {
	var options []option.ClientOption
	if b.key != nil {
		options = append(options, option.WithAuthCredentialsJSON(option.ServiceAccount, b.key))
	}
	options = append(options, b.clientOptions...)

	client, err := storage.NewClient(ctx, options...)
	if err != nil {
		return nil, fmt.Errorf("while creating the GCS client: %w", err)
	}

	return client, nil
}

// kopiaOpts builds the options of the Kopia GCS repository.
func (b *gcsBackend) kopiaOpts(opts kopia.CommonRepoOpts) kopia.GCSRepoOpts {
	return kopia.GCSRepoOpts{
		CommonRepoOpts: opts,
		BucketName:     b.cfg.BucketName,
		Prefix:         b.cfg.Prefix,
		KeyFile:        b.cfg.KeyFile,
	}
}
