//go:build integration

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

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/cloudnative-pg/machinery/pkg/log"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/iterator"

	"github.com/cloudnative-pg/klio/core/internal/kopia"
	"github.com/cloudnative-pg/klio/core/internal/repository"
	"github.com/cloudnative-pg/klio/core/internal/server/kopiaconfig"
	"github.com/cloudnative-pg/klio/core/internal/tier2"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

const (
	gcsTestBucket = "klio"
	gcsTestPrefix = "prefix"

	// gcsEmulatorHostEnv is the variable the Google client reads to reach an
	// emulator instead of the service. Kopia uses the same client, and
	// inherits the variable from the server.
	gcsEmulatorHostEnv = "STORAGE_EMULATOR_HOST"

	// backupTagName is the tag naming the backup a snapshot belongs to.
	backupTagName = "backup"
)

// newGCSEmulator starts a GCS emulator with one bucket, listening on a local
// port, and points the Google client and Kopia to it.
func newGCSEmulator(t *testing.T) *storage.Client {
	t.Helper()

	server, err := fakestorage.NewServerWithOptions(fakestorage.Options{
		Scheme: "http",
		Host:   "127.0.0.1",
		// Kopia downloads the objects from this host
		PublicHost: "127.0.0.1",
	})
	require.NoError(t, err)
	t.Cleanup(server.Stop)

	server.CreateBucketWithOpts(fakestorage.CreateBucketOpts{Name: gcsTestBucket})
	t.Setenv(gcsEmulatorHostEnv, server.URL())

	return server.Client()
}

// gcsObjectNames lists the names of the objects stored in the test bucket.
func gcsObjectNames(t *testing.T, client *storage.Client) []string {
	t.Helper()

	var names []string

	objects := client.Bucket(gcsTestBucket).Objects(context.Background(), nil)
	for {
		attrs, err := objects.Next()
		if errors.Is(err, iterator.Done) {
			return names
		}
		require.NoError(t, err)

		names = append(names, attrs.Name)
	}
}

// newGCSServerConfig returns the configuration of a server keeping tier 1 in
// a temporary directory and tier 2 in the test bucket.
func newGCSServerConfig(t *testing.T) *config.ServerConfig {
	t.Helper()

	directory := t.TempDir()

	return &config.ServerConfig{
		QueueDirectory: filepath.Join(directory, "queue"),
		Tier1: config.Tier1Config{
			EncryptionKey: "tier1-encryption-key",
			Base: config.BaseServerConfig{
				CacheDirectory:      filepath.Join(directory, "cache_tier1"),
				RepositoryDirectory: filepath.Join(directory, "base"),
			},
			Wal: config.WalServerConfig{
				WALPath: filepath.Join(directory, "wal"),
			},
		},
		Tier2: config.Tier2Config{
			EncryptionKey:  "tier2-encryption-key",
			CacheDirectory: filepath.Join(directory, "cache_tier2"),
			GCS: config.GCSConfiguration{
				Enabled:    true,
				BucketName: gcsTestBucket,
				Prefix:     gcsTestPrefix,
			},
		},
	}
}

// newKopiaClient returns a client running the Kopia binary found in the
// path, which these tests require.
func newKopiaClient(t *testing.T, configFile string) *kopia.Client {
	t.Helper()

	binary, err := kopia.LookupBinary()
	require.NoError(t, err, "the integration tests need the Kopia binary")

	return &kopia.Client{KopiaBinary: binary, ConfigFile: configFile}
}

// TestIntegrationTier2OnGCS goes through what the server does with a tier 2
// on Google Cloud Storage, with the Kopia binary and a GCS emulator: it
// creates the repositories, connects to them, and relays a base backup.
func TestIntegrationTier2OnGCS(t *testing.T) {
	ctx := context.Background()
	logger := log.FromContext(ctx)
	fs := afero.NewOsFs()

	client := newGCSEmulator(t)
	cfg := newGCSServerConfig(t)

	backend, err := tier2.NewBackend(&cfg.Tier2)
	require.NoError(t, err)

	// The first start creates the WAL repository and the Kopia one, each in
	// its own directory of the bucket
	require.NoError(t, initializeTier1(ctx, fs, cfg))
	require.NoError(t, initializeTier2(ctx, fs, cfg, backend))

	created := gcsObjectNames(t, client)
	require.Contains(t, created, gcsTestPrefix+"/wals/repository.config")
	require.Contains(t, created, gcsTestPrefix+"/base/kopia.repository")
	for _, name := range created {
		require.True(t,
			strings.HasPrefix(name, gcsTestPrefix+"/wals/") || strings.HasPrefix(name, gcsTestPrefix+"/base/"),
			"unexpected object %q", name)
	}

	// The next start finds them and creates nothing
	require.NoError(t, initializeTier2(ctx, fs, cfg, backend))
	require.Equal(t, created, gcsObjectNames(t, client))

	// A wrong encryption key is refused by both repositories
	wrongKey := *cfg
	wrongKey.Tier2.EncryptionKey = "another-encryption-key"
	require.ErrorIs(t, initializeTier2(ctx, fs, &wrongKey, backend), repository.ErrInvalidPassword)
	require.Error(t, kopiaconfig.VerifyTier2KopiaRepository(ctx, &wrongKey.Tier2, backend))
	require.NoError(t, kopiaconfig.VerifyTier2KopiaRepository(ctx, &cfg.Tier2, backend))

	// The server connects twice: to relay the backups, and to serve them
	tier2Configs, cleanup, err := setupTier2ConfigFiles(ctx, &cfg.Tier2, backend)
	require.NoError(t, err)
	defer cleanup()

	require.NoError(t, applyGlobalKopiaPolicies(ctx, tier2Configs.rwConfigFileName, cfg.Tier2.Compression))

	tier2ReadWrite := newKopiaClient(t, tier2Configs.rwConfigFileName)
	tier2ReadOnly := newKopiaClient(t, tier2Configs.roConfigFileName)

	snapshots, err := tier2ReadWrite.ListSnapshots(ctx, nil, logger.Info)
	require.NoError(t, err)
	require.Empty(t, snapshots)

	// A base backup is taken on tier 1
	tier1ConfigFile := filepath.Join(t.TempDir(), "tier1.config")
	require.NoError(t, setupTier1KopiaConfig(ctx, tier1ConfigFile, &cfg.Tier1))
	tier1 := newKopiaClient(t, tier1ConfigFile)

	pgdata := filepath.Join(t.TempDir(), "pgdata")
	require.NoError(t, os.MkdirAll(filepath.Join(pgdata, "base"), 0o750))
	for name, size := range map[string]int{"PG_VERSION": 3, "base/1": 1 << 20, "base/2": 5 << 20} {
		content := make([]byte, size)
		for i := range content {
			content[i] = name[i%len(name)]
		}
		require.NoError(t, os.WriteFile(filepath.Join(pgdata, name), content, 0o600))
	}

	require.NoError(t, tier1.SnapshotDirectory(ctx, kopia.SnapshotDirectoryOptions{
		Directory: pgdata,
		Tags:      map[string]string{backupTagName: "first"},
	}))

	tier1Snapshots, err := tier1.ListSnapshots(ctx, nil, logger.Info)
	require.NoError(t, err)
	require.Len(t, tier1Snapshots, 1)

	// ... and is relayed to tier 2
	migration := kopia.SnapshotMigrateOpts{
		SourceConfig: tier1ConfigFile,
		Sources:      []string{tier1Snapshots[0].Source.String()},
		Tags:         []string{backupTagName},
		MatchTags:    []string{backupTagName + ":first"},
	}
	require.NoError(t, tier2ReadWrite.MigrateSnapshots(ctx, migration))

	snapshots, err = tier2ReadWrite.ListSnapshots(ctx, map[string]string{backupTagName: "first"}, logger.Info)
	require.NoError(t, err)
	require.Len(t, snapshots, 1)
	require.Equal(t, "first", snapshots[0].Tag(backupTagName))
	require.Equal(t, tier1Snapshots[0].Source, snapshots[0].Source)
	require.Empty(t, snapshots[0].IncompleteReason)

	verification, err := tier2ReadWrite.VerifySnapshots(ctx, snapshots[0].RootEntry.ObjID)
	require.NoError(t, err)
	require.Zero(t, verification.ErrorCount)

	// Relaying the same backup again changes nothing
	require.NoError(t, tier2ReadWrite.MigrateSnapshots(ctx, migration))
	again, err := tier2ReadWrite.ListSnapshots(ctx, nil, logger.Info)
	require.NoError(t, err)
	require.Len(t, again, 1)
	require.Equal(t, snapshots[0].ID, again[0].ID)

	// The read-only connection, the one of the Kopia server, sees the
	// backup and cannot change it
	served, err := tier2ReadOnly.ListSnapshots(ctx, nil, logger.Info)
	require.NoError(t, err)
	require.Len(t, served, 1)
	require.Equal(t, snapshots[0].ID, served[0].ID)
	require.Error(t, tier2ReadOnly.DeleteSnapshot(ctx, served[0].ID))

	// The backup can be read back from the bucket
	restored := filepath.Join(t.TempDir(), "restored")
	require.NoError(t, tier2ReadOnly.RestoreSnapshot(ctx, served[0].ID, restored))
	for _, name := range []string{"PG_VERSION", "base/1", "base/2"} {
		want, err := os.ReadFile(filepath.Join(pgdata, name)) //nolint:gosec // the test created the file
		require.NoError(t, err)
		got, err := os.ReadFile(filepath.Join(restored, name)) //nolint:gosec // Kopia restored the file
		require.NoError(t, err)
		require.Equal(t, want, got, "content of %s", name)
	}

	// Kopia kept to its directory: the WAL repository is as it was created
	for _, name := range gcsObjectNames(t, client) {
		if strings.HasPrefix(name, gcsTestPrefix+"/wals/") {
			require.Equal(t, gcsTestPrefix+"/wals/repository.config", name)
		}
	}

	// The backup can be removed from tier 2, as retention does
	require.NoError(t, tier2ReadWrite.DeleteSnapshot(ctx, snapshots[0].ID))
	snapshots, err = tier2ReadWrite.ListSnapshots(ctx, nil, logger.Info)
	require.NoError(t, err)
	require.Empty(t, snapshots)
}

// TestIntegrationTier2OnGCSWithKeyFile verifies that Kopia is given the
// service account key file, and that the repository cannot be reached without
// it.
func TestIntegrationTier2OnGCSWithKeyFile(t *testing.T) {
	ctx := context.Background()
	fs := afero.NewOsFs()

	newGCSEmulator(t)
	cfg := newGCSServerConfig(t)

	// The emulator does not check the credentials: any key will do
	keyFile := filepath.Join(t.TempDir(), "key.json")
	require.NoError(t, os.WriteFile(keyFile, []byte(`{"type": "service_account"}`), 0o600))
	cfg.Tier2.GCS.KeyFile = keyFile

	// The backend reads the key file when it is created
	backend, err := tier2.NewBackend(&cfg.Tier2)
	require.NoError(t, err)

	require.NoError(t, initializeTier2(ctx, fs, cfg, backend))

	tier2Configs, cleanup, err := setupTier2ConfigFiles(ctx, &cfg.Tier2, backend)
	require.NoError(t, err)
	defer cleanup()

	// Kopia keeps the path of the key file, and not the key, in its
	// configuration: the commands that follow read the key from the file
	for _, configFile := range []string{tier2Configs.rwConfigFileName, tier2Configs.roConfigFileName} {
		content, err := os.ReadFile(configFile) //nolint:gosec // the test created the file
		require.NoError(t, err)

		var kopiaConfig struct {
			Storage struct {
				Type   string `json:"type"`
				Config struct {
					Bucket          string          `json:"bucket"`
					Prefix          string          `json:"prefix"`
					CredentialsFile string          `json:"credentialsFile"`
					Credentials     json.RawMessage `json:"credentials"`
				} `json:"config"`
			} `json:"storage"`
		}
		require.NoError(t, json.Unmarshal(content, &kopiaConfig))
		require.Equal(t, "gcs", kopiaConfig.Storage.Type)
		require.Equal(t, gcsTestBucket, kopiaConfig.Storage.Config.Bucket)
		require.Equal(t, gcsTestPrefix+"/base/", kopiaConfig.Storage.Config.Prefix)
		require.Equal(t, keyFile, kopiaConfig.Storage.Config.CredentialsFile)
		require.Empty(t, kopiaConfig.Storage.Config.Credentials)
	}

	// Without the key file there is no backend, and Kopia refuses to run
	require.NoError(t, os.Remove(keyFile))

	_, err = tier2.NewBackend(&cfg.Tier2)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Error(t, kopiaconfig.VerifyTier2KopiaRepository(ctx, &cfg.Tier2, backend))
}
