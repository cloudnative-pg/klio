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

package retention

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cloudnative-pg/klio/core/internal/client/klioclient"
	"github.com/cloudnative-pg/klio/core/internal/grpc"
	"github.com/cloudnative-pg/klio/core/internal/policy"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// stubTier2Client is a minimal backupDeleter stub for testing
// protectUnsyncedToTier2 without a real Kopia client. backups are its
// complete backups, incomplete the ones missing some snapshot and partial
// every backup not fully present.
type stubTier2Client struct {
	backups    klioclient.BackupList
	incomplete klioclient.BackupList
	partial    []klioclient.IncompleteBackup
	listErr    error
}

func (s *stubTier2Client) ListIncompleteBackups(_ context.Context, _ string) ([]klioclient.IncompleteBackup, error) {
	return s.partial, s.listErr
}

func (s *stubTier2Client) ListBackups(_ context.Context, _ string) (klioclient.BackupList, error) {
	return s.backups, s.listErr
}

func (s *stubTier2Client) ListBackupsByCompleteness(
	_ context.Context, _ string,
) (klioclient.BackupList, klioclient.BackupList, error) {
	return s.backups, s.incomplete, s.listErr
}

func (s *stubTier2Client) DeleteBackup(_ context.Context, _ string, _ string) error {
	return nil
}

// stubDeleter is a backupDeleter that records the deletions and fails the ones
// named in failing.
type stubDeleter struct {
	failing    map[string]error
	complete   klioclient.BackupList
	incomplete []klioclient.IncompleteBackup
	deleted    []string
}

func (s *stubDeleter) ListIncompleteBackups(_ context.Context, _ string) ([]klioclient.IncompleteBackup, error) {
	return s.incomplete, nil
}

func (s *stubDeleter) ListBackups(_ context.Context, _ string) (klioclient.BackupList, error) {
	return s.complete, nil
}

func (s *stubDeleter) ListBackupsByCompleteness(
	_ context.Context, _ string,
) (klioclient.BackupList, klioclient.BackupList, error) {
	return nil, nil, nil
}

func (s *stubDeleter) DeleteBackup(_ context.Context, host string, name string) error {
	if err := s.failing[name]; err != nil {
		return err
	}

	s.deleted = append(s.deleted, host+"/"+name)

	return nil
}

func TestProtectUnsyncedToTier2(t *testing.T) {
	backup := func(name string, startedAt int64) klioclient.BackupMetadata {
		return klioclient.BackupMetadata{Name: name, StartedAt: startedAt, StoppedAt: startedAt}
	}

	tests := []struct {
		name       string
		candidates klioclient.BackupList
		// complete are the complete tier1 backups; nil means the candidates.
		complete    klioclient.BackupList
		tier2       klioclient.BackupList
		partial     []klioclient.IncompleteBackup
		tier2Latest int32
		tier2Err    error
		want        klioclient.BackupList
		wantErr     bool
	}{
		{
			name:        "candidate present on tier2 is kept for deletion",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2:       klioclient.BackupList{backup("backup-1", 1)},
			tier2Latest: 2,
			want:        klioclient.BackupList{backup("backup-1", 1)},
		},
		{
			name:        "candidate absent from tier2 is protected (not deleted)",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2:       klioclient.BackupList{},
			tier2Latest: 2,
			want:        nil,
		},
		{
			name:        "mixed candidates: only the synced one survives",
			candidates:  klioclient.BackupList{backup("backup-1", 1), backup("backup-2", 2)},
			tier2:       klioclient.BackupList{backup("backup-2", 2)},
			tier2Latest: 2,
			want:        klioclient.BackupList{backup("backup-2", 2)},
		},
		{
			// The relay never copies it again, so tier1 must not wait for it.
			name:        "candidate that tier2 retention moved past is kept for deletion",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2:       klioclient.BackupList{backup("backup-2", 2), backup("backup-3", 3)},
			tier2Latest: 2,
			want:        klioclient.BackupList{backup("backup-1", 1)},
		},
		{
			// The next relay completes it from tier1, whatever its age.
			name:        "candidate that tier2 holds in part is protected",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2:       klioclient.BackupList{backup("backup-2", 2), backup("backup-3", 3)},
			partial:     []klioclient.IncompleteBackup{{BackupName: "backup-1"}},
			tier2Latest: 2,
			want:        nil,
		},
		{
			name:        "candidate that tier2 has room for is protected",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2:       klioclient.BackupList{backup("backup-2", 2)},
			tier2Latest: 2,
			want:        nil,
		},
		{
			// Tier2 retention keeps backup-3 and backup-4, so the relay
			// skips backup-2.
			name:       "candidate that the relay skips is kept for deletion",
			candidates: klioclient.BackupList{backup("backup-2", 2)},
			complete: klioclient.BackupList{
				backup("backup-1", 1), backup("backup-2", 2), backup("backup-3", 3), backup("backup-4", 4),
			},
			tier2:       klioclient.BackupList{backup("backup-1", 1)},
			tier2Latest: 2,
			want:        klioclient.BackupList{backup("backup-2", 2)},
		},
		{
			name:        "tier2 retention disabled protects every unsynced candidate",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2:       klioclient.BackupList{backup("backup-2", 2), backup("backup-3", 3)},
			tier2Latest: 0,
			want:        nil,
		},
		{
			name:        "tier2 listing error fails closed",
			candidates:  klioclient.BackupList{backup("backup-1", 1)},
			tier2Err:    errors.New("boom"),
			tier2Latest: 2,
			want:        nil,
			wantErr:     true,
		},
		{
			name:        "no candidates is a no-op",
			candidates:  nil,
			tier2:       klioclient.BackupList{backup("backup-1", 1)},
			tier2Latest: 2,
			want:        nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &stubTier2Client{backups: tt.tier2, partial: tt.partial, listErr: tt.tier2Err}

			complete := tt.complete
			if complete == nil {
				complete = tt.candidates
			}

			got, err := protectUnsyncedToTier2(context.Background(), "cluster-a", tt.candidates, complete, client,
				&grpc.TierRetentionPolicy{Latest: tt.tier2Latest})

			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			sameName := func(a, b klioclient.BackupMetadata) bool { return a.Name == b.Name }
			if !slices.EqualFunc(got, tt.want, sameName) {
				t.Fatalf("protectUnsyncedToTier2() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestDeletionCandidates(t *testing.T) {
	backup := func(name string, startedAt int64) klioclient.BackupMetadata {
		return klioclient.BackupMetadata{Name: name, StartedAt: startedAt, StoppedAt: startedAt}
	}

	tests := []struct {
		name     string
		latest   int
		complete klioclient.BackupList
		// tier2 is the complete tier2 backup list. When nil, there is no
		// sync guard.
		tier2       klioclient.BackupList
		tier2Latest int32
		want        []string
	}{
		{
			name:     "out-of-policy complete backup is deleted",
			latest:   1,
			complete: klioclient.BackupList{backup("b1", 1), backup("b2", 2)},
			want:     []string{"b1"},
		},
		{
			name:        "sync guard keeps a complete backup not complete on tier2",
			latest:      1,
			complete:    klioclient.BackupList{backup("b1", 1), backup("b2", 2)},
			tier2:       klioclient.BackupList{backup("b2", 2)},
			tier2Latest: 2,
			want:        nil,
		},
		{
			// With a tier2 retention tighter than tier1's, tier2 drops b1
			// while tier1 still keeps it, and no relay brings it back.
			name:        "sync guard releases a backup that tier2 retention moved past",
			latest:      2,
			complete:    klioclient.BackupList{backup("b1", 1), backup("b2", 2), backup("b3", 3)},
			tier2:       klioclient.BackupList{backup("b3", 3)},
			tier2Latest: 1,
			want:        []string{"b1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tc := tierConfig{name: "tier1"}
			retentionPolicy := &grpc.RetentionPolicy{}
			if tt.tier2 != nil {
				tc.syncGuardClient = &stubTier2Client{backups: tt.tier2}
				retentionPolicy.Tier2Policy = &grpc.TierRetentionPolicy{Latest: tt.tier2Latest}
			}

			got, err := deletionCandidates(context.Background(), "cluster-a", tc, retentionPolicy,
				&policy.LatestPolicy{Count: tt.latest}, tt.complete)
			if err != nil {
				t.Fatalf("deletionCandidates() error = %v", err)
			}

			var names []string
			for _, b := range got {
				names = append(names, b.Name)
			}
			if !slices.Equal(names, tt.want) {
				t.Fatalf("deletionCandidates() = %v, want %v", names, tt.want)
			}
		})
	}
}

func TestPolicyFromProto(t *testing.T) {
	t.Run("a negative latest is rejected", func(t *testing.T) {
		_, err := policyFromProto(&grpc.TierRetentionPolicy{Latest: -1})
		if !errors.Is(err, config.ErrInvalidRetentionLatest) {
			t.Fatalf("policyFromProto() error = %v, want %v", err, config.ErrInvalidRetentionLatest)
		}
	})

	t.Run("zero and positive values are accepted", func(t *testing.T) {
		for _, latest := range []int32{0, 1, 10} {
			if _, err := policyFromProto(&grpc.TierRetentionPolicy{Latest: latest}); err != nil {
				t.Errorf("policyFromProto(latest=%d) unexpected error: %v", latest, err)
			}
		}
	})

	t.Run("a recovery window builds a recovery window policy", func(t *testing.T) {
		got, err := policyFromProto(&grpc.TierRetentionPolicy{RecoveryWindowDays: 14})
		if err != nil {
			t.Fatalf("policyFromProto() error = %v", err)
		}

		window, ok := got.(*policy.RecoveryWindowPolicy)
		if !ok || window.Days != 14 {
			t.Fatalf("policyFromProto() = %v, want a 14-day recovery window", got)
		}
	})

	t.Run("a negative recovery window is rejected", func(t *testing.T) {
		for _, days := range []int32{-1, -30} {
			_, err := policyFromProto(&grpc.TierRetentionPolicy{RecoveryWindowDays: days})
			if !errors.Is(err, config.ErrInvalidRecoveryWindow) {
				t.Errorf("policyFromProto(%d days) error = %v, want %v", days, err, config.ErrInvalidRecoveryWindow)
			}
		}
	})

	t.Run("latest and a recovery window together are rejected", func(t *testing.T) {
		_, err := policyFromProto(&grpc.TierRetentionPolicy{Latest: 1, RecoveryWindowDays: 7})
		if !errors.Is(err, config.ErrConflictingRetentionPolicy) {
			t.Fatalf("policyFromProto() error = %v, want %v", err, config.ErrConflictingRetentionPolicy)
		}
	})
}

func TestDeleteBackupsContinuesAfterAFailure(t *testing.T) {
	errBoom := errors.New("boom")
	deleter := &stubDeleter{failing: map[string]error{"b": errBoom}}

	deleted, err := deleteBackups(context.Background(), deleter, []hostBackupName{
		{Host: "cluster", Name: "a"},
		{Host: "cluster", Name: "b"},
		{Host: "cluster", Name: "c"},
	})

	if deleted != 2 {
		t.Errorf("deleteBackups() deleted %d backups, want 2", deleted)
	}

	if !errors.Is(err, errBoom) {
		t.Errorf("deleteBackups() error = %v, want it to wrap %v", err, errBoom)
	}

	if want := []string{"cluster/a", "cluster/c"}; !slices.Equal(deleter.deleted, want) {
		t.Errorf("deleted backups = %v, want %v", deleter.deleted, want)
	}
}

func TestDeleteBackupsWithoutFailures(t *testing.T) {
	deleter := &stubDeleter{}

	deleted, err := deleteBackups(context.Background(), deleter, []hostBackupName{
		{Host: "cluster", Name: "a"},
	})

	if err != nil || deleted != 1 {
		t.Errorf("deleteBackups() = (%d, %v), want (1, nil)", deleted, err)
	}
}

func TestBackupNames(t *testing.T) {
	got := backupNames([]hostBackupName{{Host: "h1", Name: "a"}, {Host: "h2", Name: "b"}})

	if want := []string{"h1/a", "h2/b"}; !slices.Equal(got, want) {
		t.Errorf("backupNames() = %v, want %v", got, want)
	}
}

// With a tier2 recovery window, the tier1 sync guard deletes a backup that
// tier1 drops only when tier2 holds it or tier2's window would not keep it.
func TestDeletionCandidatesRecoveryWindow(t *testing.T) {
	day := 24 * time.Hour
	now := time.Now()
	backup := func(name string, stoppedAgo time.Duration) klioclient.BackupMetadata {
		stoppedAt := now.Add(-stoppedAgo)

		return klioclient.BackupMetadata{
			Name:      name,
			StartedAt: stoppedAt.Add(-time.Minute).Unix(),
			StoppedAt: stoppedAt.Unix(),
		}
	}

	// tier1 keeps 1w: b8 is the newest before its window, so b10 drops.
	complete := klioclient.BackupList{backup("b10", 10*day), backup("b8", 8*day), backup("b3", 3*day)}
	tier1Policy := &policy.RecoveryWindowPolicy{Days: 7}

	tests := []struct {
		name      string
		tier2Days int32
		want      []string
	}{
		{
			// tier2 keeps only b3, the newest before its 1d window: it will
			// never need b10, so tier1 can delete it.
			name:      "a backup that a tighter tier2 window drops is released",
			tier2Days: 1,
			want:      []string{"b10"},
		},
		{
			// tier2 keeps everything within 2w, b10 included: tier1 holds it
			// until the relay copies it.
			name:      "a backup that a looser tier2 window keeps is protected",
			tier2Days: 14,
			want:      nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tc := tierConfig{
				name:            "tier1",
				syncGuardClient: &stubTier2Client{backups: klioclient.BackupList{backup("b3", 3*day)}},
			}
			retentionPolicy := &grpc.RetentionPolicy{
				Tier2Policy: &grpc.TierRetentionPolicy{RecoveryWindowDays: tt.tier2Days},
			}

			got, err := deletionCandidates(context.Background(), "cluster-a", tc, retentionPolicy, tier1Policy, complete)
			if err != nil {
				t.Fatalf("deletionCandidates() error = %v", err)
			}

			var names []string
			for _, b := range got {
				names = append(names, b.Name)
			}
			if !slices.Equal(names, tt.want) {
				t.Fatalf("deletionCandidates() = %v, want %v", names, tt.want)
			}
		})
	}
}
