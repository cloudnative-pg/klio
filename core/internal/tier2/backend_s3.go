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

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	aferoS3 "github.com/fclairamb/afero-s3"
	"github.com/spf13/afero"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/internal/tier2/awscreds"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// s3Backend is the tier 2 backend for Amazon S3 and S3-compatible storage.
type s3Backend struct {
	cfg *config.Tier2Config
}

// InitializeKopiaRepository implements Backend.
func (b *s3Backend) InitializeKopiaRepository(ctx context.Context, opts kopia.CommonRepoOpts) error {
	return kopia.InitializeS3(ctx, b.kopiaOpts(opts))
}

// ConnectKopiaRepository implements Backend.
func (b *s3Backend) ConnectKopiaRepository(
	ctx context.Context,
	configFileName string,
	opts kopia.CommonRepoOpts,
) error {
	return kopia.ConnectS3(ctx, configFileName, b.kopiaOpts(opts))
}

// Connect implements Backend.
func (b *s3Backend) Connect(ctx context.Context, directory string) (afero.Fs, error) {
	client, err := CreateAWSS3Client(ctx, b.cfg)
	if err != nil {
		return nil, err
	}

	return afero.NewBasePathFs(
		aferoS3.NewFsFromClient(b.cfg.S3.BucketName, client),
		path.Join(b.cfg.S3.Prefix, directory),
	), nil
}

// kopiaOpts builds the options of the Kopia S3 repository.
func (b *s3Backend) kopiaOpts(opts kopia.CommonRepoOpts) kopia.S3RepoOpts {
	return kopia.S3RepoOpts{
		CommonRepoOpts:     opts,
		BucketName:         b.cfg.S3.BucketName,
		Endpoint:           b.cfg.S3.Endpoint,
		Region:             b.cfg.S3.Region,
		Prefix:             b.cfg.S3.Prefix,
		AccessKeyID:        b.cfg.S3.AccessKeyID,
		SecretAccessKey:    b.cfg.S3.SecretAccessKey,
		SessionToken:       b.cfg.S3.SessionToken,
		CustomCABundleFile: b.cfg.S3.CustomCABundleFile,
	}
}

// CreateAWSS3Client creates an AWS S3 client configured from the tier2 configuration.
func CreateAWSS3Client(ctx context.Context, cfg *config.Tier2Config) (*s3.Client, error) {
	// Build configuration options
	var opts []func(*awsconfig.LoadOptions) error

	// Set region if provided
	if cfg.S3.Region != "" {
		opts = append(opts, awsconfig.WithRegion(cfg.S3.Region))
	}

	// Set credentials if provided. When only the shared credentials file is
	// set (by the operator), re-read it on rotation instead of letting the SDK
	// cache its keys for the process lifetime.
	if cfg.S3.AccessKeyID != "" || cfg.S3.SecretAccessKey != "" || cfg.S3.SessionToken != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				cfg.S3.AccessKeyID,
				cfg.S3.SecretAccessKey,
				cfg.S3.SessionToken,
			),
		))
	} else if path := os.Getenv("AWS_SHARED_CREDENTIALS_FILE"); path != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			awscreds.NewSharedCredentialsFileProvider(path, os.Getenv("AWS_PROFILE")),
		))
	}

	// Set custom HTTP client with custom CA bundle if provided
	if cfg.S3.CustomCABundleFile != "" {
		httpClient, err := awscreds.NewHTTPClientWithCABundle(ctx, cfg.S3.CustomCABundleFile)
		if err != nil {
			return nil, err
		}
		opts = append(opts, awsconfig.WithHTTPClient(httpClient))
	}

	// Load AWS configuration
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("while loading AWS config: %w", err)
	}

	// Create S3 client options
	var s3Opts []func(*s3.Options)

	// Set custom endpoint and force path style if endpoint is defined
	if cfg.S3.Endpoint != "" {
		s3Opts = append(s3Opts, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(cfg.S3.Endpoint)
			o.UsePathStyle = true
		})
	}

	s3Client := s3.NewFromConfig(awsCfg, s3Opts...)

	return s3Client, nil
}
