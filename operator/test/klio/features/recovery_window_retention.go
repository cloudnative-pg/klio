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

package features

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	cnpgv1 "github.com/cloudnative-pg/api/pkg/api/v1"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/e2e-framework/klient/k8s/resources"
	"sigs.k8s.io/e2e-framework/klient/wait"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/pkg/types"

	kliov1alpha1 "github.com/cloudnative-pg/klio/operator/api/v1alpha1"
	"github.com/cloudnative-pg/klio/operator/test/klio/kopiaexec"
	machineryConditions "github.com/cloudnative-pg/klio/operator/test/machinery/pkg/conditions"
)

// RecoveryWindowRetentionFeature verifies a recoveryWindowDays retention policy:
// the windows reach the Klio server. Backups older than the windows are
// planted on both tiers, as Kopia snapshots carrying an old completion time,
// and each tier keeps the backups inside its window plus the newest one
// before it, and deletes the rest.
type RecoveryWindowRetentionFeature struct {
	config RecoveryWindowRetentionFeatureConfig
}

// RecoveryWindowRetentionFeatureConfig holds the configuration for creating
// a recovery window retention feature test.
type RecoveryWindowRetentionFeatureConfig struct {
	// Name of the feature test.
	Name string
	// Setup function to initialize test resources.
	Setup types.StepFunc
	// Teardown function to clean up test resources.
	Teardown types.StepFunc
	// Backups are the backup resources to be created.
	Backups []*cnpgv1.Backup
	// KlioServer is the Klio server resource.
	KlioServer *kliov1alpha1.Server
	// Namespace is the namespace where resources are created.
	Namespace string
	// InstancePodName is the cluster instance whose klio-plugin sidecar
	// reads back the stored retention policy.
	InstancePodName string
	// PluginContainerName is the name of the klio-plugin sidecar container.
	PluginContainerName string
	// ClientConfigPath is the Klio configuration file inside the sidecar.
	ClientConfigPath string
	// ClusterName is the name of the CNPG cluster, the Kopia source host of
	// its backups.
	ClusterName string
	// Tier1WindowDays and Tier2WindowDays are the configured recovery
	// windows, in days.
	Tier1WindowDays int32
	Tier2WindowDays int32
	// OldBackups are planted on both tiers after the real backups.
	OldBackups []OldBackup
	// Tier1Kept and Tier2Kept are the backups, real and planted, that each
	// tier keeps once retention has run.
	Tier1Kept int32
	Tier2Kept int32
	// Tier1Deleted are the planted backups that tier1 retention deletes.
	Tier1Deleted []string
	// BackupTimeout is the timeout for each backup to complete (defaults to 2 minutes).
	BackupTimeout time.Duration
	// ConvergeTimeout is the timeout for tier2 to receive every backup
	// (defaults to 5 minutes).
	ConvergeTimeout time.Duration
	// StableFor is how long the backup counts must not change once
	// converged (defaults to 3 minutes, several sweeper passes).
	StableFor time.Duration
	// CheckInterval is the interval for checking status (defaults to 10 seconds).
	CheckInterval time.Duration
}

// OldBackup is a backup planted with a completion time in the past.
type OldBackup struct {
	// Name is the backup name.
	Name string
	// StoppedAgo is how long before the test the backup completed.
	StoppedAgo time.Duration
}

// NewRecoveryWindowRetentionFeature creates a new
// RecoveryWindowRetentionFeature with the given configuration.
func NewRecoveryWindowRetentionFeature(
	config RecoveryWindowRetentionFeatureConfig,
) *RecoveryWindowRetentionFeature {
	if config.BackupTimeout <= 0 {
		config.BackupTimeout = 2 * time.Minute
	}
	if config.ConvergeTimeout <= 0 {
		config.ConvergeTimeout = 5 * time.Minute
	}
	if config.StableFor <= 0 {
		config.StableFor = 3 * time.Minute
	}
	if config.CheckInterval <= 0 {
		config.CheckInterval = 10 * time.Second
	}

	return &RecoveryWindowRetentionFeature{config: config}
}

// Name returns the name of the feature.
func (f *RecoveryWindowRetentionFeature) Name() string {
	return f.config.Name
}

// Setup initializes the feature test.
func (f *RecoveryWindowRetentionFeature) Setup() types.StepFunc {
	return f.config.Setup
}

// Teardown cleans up resources after the test is run.
func (f *RecoveryWindowRetentionFeature) Teardown() types.StepFunc {
	return f.config.Teardown
}

// Run executes the feature test.
func (f *RecoveryWindowRetentionFeature) Run() types.StepFunc {
	return func(ctx context.Context, t *testing.T, cfg *envconf.Config) context.Context {
		t.Helper()

		r, err := resources.New(cfg.Client().RESTConfig())
		require.NoError(t, err, "failed to create resources client")

		for i, backup := range f.config.Backups {
			t.Logf("Creating backup %d/%d: %s", i+1, len(f.config.Backups), backup.Name)
			require.NoError(t, r.Create(ctx, backup), "failed to create backup %s", backup.Name)

			err = wait.For(
				machineryConditions.BackupIsCompleted(r, backup),
				wait.WithTimeout(f.config.BackupTimeout),
				wait.WithInterval(f.config.CheckInterval),
			)
			require.NoError(t, err, "backup %s did not complete", backup.Name)
		}

		f.requireStoredWindows(ctx, t, r)
		t.Log("Recovery windows stored on the Klio server")

		realCount := int32(len(f.config.Backups)) //nolint:gosec
		t.Logf("Waiting for both tiers to hold the %d real backup(s)", realCount)
		err = wait.For(checkBackupCounts(r, f.config.Namespace, f.config.KlioServer.Name, realCount, realCount),
			wait.WithTimeout(f.config.ConvergeTimeout),
			wait.WithInterval(f.config.CheckInterval),
		)
		require.NoError(t, err, "the real backups did not reach both tiers")

		// Tier2 first: a planted backup missing from tier2 but kept by its
		// window would be held on tier1 waiting for a relay.
		podName := f.config.KlioServer.Name + klioPodSuffix
		startWAL := f.config.Backups[0].Status.BeginWal
		for _, pattern := range []string{kopiaexec.Tier2RWConfigPattern, kopiaexec.Tier1ConfigPattern} {
			for _, old := range f.config.OldBackups {
				f.plantOldBackup(ctx, t, r, podName, pattern, old, startWAL)
			}
		}
		t.Logf("Planted %d old backup(s) on both tiers", len(f.config.OldBackups))

		t.Logf("Waiting for tier1 to keep %d backup(s) and tier2 %d", f.config.Tier1Kept, f.config.Tier2Kept)
		err = wait.For(func(ctx context.Context) (bool, error) {
			ok, err := f.checkRetentionApplied(ctx, r, podName)

			return err == nil && ok, nil
		},
			wait.WithTimeout(f.config.ConvergeTimeout),
			wait.WithInterval(f.config.CheckInterval),
		)
		require.NoError(t, err, "recovery window retention did not converge")

		t.Logf("Checking that retention deletes nothing else for %s", f.config.StableFor)
		var lastErr error
		deadline := time.Now().Add(f.config.StableFor)
		for time.Now().Before(deadline) {
			ok, err := f.checkRetentionApplied(ctx, r, podName)
			if err != nil {
				lastErr = err
				t.Logf("Transient error checking backups during stability window: %v", err)
			} else {
				lastErr = nil
				require.True(t, ok, "backup set changed during stability window")
			}

			select {
			case <-ctx.Done():
				require.NoError(t, ctx.Err())
			case <-time.After(f.config.CheckInterval):
			}
		}
		require.NoError(t, lastErr, "backup-list check did not recover before end of stability window")

		t.Log("Recovery window retention test completed")

		return ctx
	}
}

// storedRetentionPolicy is the subset of `klio retention get` JSON output
// this feature needs. The field names are the protobuf ones.
//
//nolint:tagliatelle
type storedRetentionPolicy struct {
	RetentionPolicy struct {
		Tier1Policy struct {
			RecoveryWindowDays int32 `json:"recovery_window_days"`
		} `json:"tier1_policy"`
		Tier2Policy struct {
			RecoveryWindowDays int32 `json:"recovery_window_days"`
		} `json:"tier2_policy"`
	} `json:"retention_policy"`
}

// requireStoredWindows checks, through the klio-plugin sidecar, that the
// Klio server stored the configured recovery windows.
func (f *RecoveryWindowRetentionFeature) requireStoredWindows(
	ctx context.Context,
	t *testing.T,
	r *resources.Resources,
) {
	t.Helper()

	var stdout, stderr bytes.Buffer
	cmd := []string{"klio", "retention", "get", "--config", f.config.ClientConfigPath}
	err := r.ExecInPod(ctx, f.config.Namespace, f.config.InstancePodName, f.config.PluginContainerName,
		cmd, &stdout, &stderr)
	require.NoError(t, err, "klio retention get failed: %s", stderr.String())

	var stored storedRetentionPolicy
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &stored), "unexpected output: %s", stdout.String())
	require.Equal(t, f.config.Tier1WindowDays, stored.RetentionPolicy.Tier1Policy.RecoveryWindowDays)
	require.Equal(t, f.config.Tier2WindowDays, stored.RetentionPolicy.Tier2Policy.RecoveryWindowDays)
}

// plantOldBackup creates, with a direct Kopia connection from the Klio
// server pod, the metadata, pgdata and controldata snapshots of a backup that
// completed old.StoppedAgo ago.
func (f *RecoveryWindowRetentionFeature) plantOldBackup(
	ctx context.Context,
	t *testing.T,
	r *resources.Resources,
	podName, configPattern string,
	old OldBackup,
	startWAL string,
) {
	t.Helper()

	configFile, err := kopiaexec.ConfigFile(ctx, r, f.config.Namespace, podName, serverContainerName, configPattern)
	require.NoError(t, err)

	stoppedAt := time.Now().Add(-old.StoppedAgo)
	dir := "/tmp/old-backups/" + old.Name
	metadata, err := json.Marshal(map[string]any{
		"name":        old.Name,
		"clusterName": f.config.ClusterName,
		"startWal":    startWAL,
		"endWal":      startWAL,
		"tli":         1,
		"pgData":      dir + "/pgdata",
		"startedAt":   stoppedAt.Add(-time.Minute).Unix(),
		"stoppedAt":   stoppedAt.Unix(),
	})
	require.NoError(t, err)

	parts := []string{"pgdata", "controldata", "metadata"}
	script := make([]string, 0, 5+len(parts))
	script = append(script,
		"set -e",
		fmt.Sprintf("mkdir -p %[1]s/metadata %[1]s/pgdata %[1]s/controldata", dir),
		fmt.Sprintf("echo 18 > %s/pgdata/PG_VERSION", dir),
		fmt.Sprintf("echo old > %s/controldata/pg_control", dir),
		// Base64 keeps the JSON out of the shell's quoting.
		fmt.Sprintf("echo %s | base64 -d > %s/metadata/metadata.json",
			base64.StdEncoding.EncodeToString(metadata), dir),
	)
	for _, part := range parts {
		script = append(script, strings.Join([]string{
			"kopia", "snapshot", "create", dir + "/" + part,
			"--disable-file-logging", "--config-file=" + configFile,
			"--override-source=" + f.config.ClusterName + "@" + f.config.ClusterName + ":" + dir + "/" + part,
			"--tags=" + backupNameTagName + ":" + old.Name,
			"--tags=" + backupContentTagName + ":" + part,
		}, " "))
	}

	var stdout, stderr bytes.Buffer
	cmd := []string{"sh", "-c", strings.Join(script, "\n")}
	err = r.ExecInPod(ctx, f.config.Namespace, podName, serverContainerName, cmd, &stdout, &stderr)
	require.NoError(t, err, "failed to plant backup %q: %s", old.Name, stderr.String())
}

// namedBackup is the subset of `klio admin list-backups` JSON output that
// checkRetentionApplied needs.
type namedBackup struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// checkRetentionApplied checks that each tier holds the expected number of
// backups and tier1 no longer holds any backup in Tier1Deleted. ExecInPod and
// JSON decode failures are returned as errors so callers can distinguish
// transient probe failures from backup set changes.
func (f *RecoveryWindowRetentionFeature) checkRetentionApplied(
	ctx context.Context,
	r *resources.Resources,
	podName string,
) (bool, error) {
	var stdout, stderr bytes.Buffer
	cmd := []string{"klio", "admin", "list-backups"}
	if err := r.ExecInPod(ctx, f.config.Namespace, podName, serverContainerName, cmd, &stdout, &stderr); err != nil {
		return false, fmt.Errorf("klio admin list-backups failed (%s): %w", strings.TrimSpace(stderr.String()), err)
	}

	var backups []namedBackup
	if err := json.Unmarshal(stdout.Bytes(), &backups); err != nil {
		return false, fmt.Errorf("unmarshal list-backups output %q: %w", stdout.String(), err)
	}

	var tier1, tier2 int32
	for _, b := range backups {
		if b.Annotations[tier1AnnotationName] == presentAnnotationValue {
			if slices.Contains(f.config.Tier1Deleted, b.Name) {
				return false, nil
			}
			tier1++
		}
		if b.Annotations[tier2AnnotationName] == presentAnnotationValue {
			tier2++
		}
	}

	return tier1 == f.config.Tier1Kept && tier2 == f.config.Tier2Kept, nil
}
