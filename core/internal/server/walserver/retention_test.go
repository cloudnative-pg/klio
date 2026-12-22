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

package walserver

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/cloudnative-pg/klio/core/internal/grpc"
	"github.com/cloudnative-pg/klio/core/internal/repository"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

func TestValidateRetentionPolicy(t *testing.T) {
	tests := []struct {
		name   string
		policy *grpc.RetentionPolicy
		want   error
	}{
		{name: "nil", policy: nil},
		{name: "empty", policy: &grpc.RetentionPolicy{}},
		{
			name: "valid latest and recovery window on separate tiers",
			policy: &grpc.RetentionPolicy{
				Tier1Policy: &grpc.TierRetentionPolicy{Latest: 3},
				Tier2Policy: &grpc.TierRetentionPolicy{RecoveryWindowDays: 30},
			},
		},
		{
			name: "zero values disable retention",
			policy: &grpc.RetentionPolicy{
				Tier1Policy: &grpc.TierRetentionPolicy{Latest: 0},
				Tier2Policy: &grpc.TierRetentionPolicy{RecoveryWindowDays: 0},
			},
		},
		{
			name: "negative latest on tier1",
			policy: &grpc.RetentionPolicy{
				Tier1Policy: &grpc.TierRetentionPolicy{Latest: -1},
			},
			want: config.ErrInvalidRetentionLatest,
		},
		{
			name: "negative recovery window on tier2",
			policy: &grpc.RetentionPolicy{
				Tier2Policy: &grpc.TierRetentionPolicy{RecoveryWindowDays: -7},
			},
			want: config.ErrInvalidRecoveryWindow,
		},
		{
			name: "conflicting fields on tier1",
			policy: &grpc.RetentionPolicy{
				Tier1Policy: &grpc.TierRetentionPolicy{Latest: 2, RecoveryWindowDays: 7},
			},
			want: config.ErrConflictingRetentionPolicy,
		},
		{
			name: "conflicting fields on tier2",
			policy: &grpc.RetentionPolicy{
				Tier2Policy: &grpc.TierRetentionPolicy{Latest: 1, RecoveryWindowDays: 14},
			},
			want: config.ErrConflictingRetentionPolicy,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRetentionPolicy(tt.policy)
			if tt.want == nil && err != nil {
				t.Fatalf("validateRetentionPolicy() error = %v", err)
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("validateRetentionPolicy() error = %v, want %v", err, tt.want)
			}
		})
	}
}

// testClusterContext returns ctx authenticated as a client of test-cluster.
func testClusterContext(ctx context.Context) context.Context {
	return peer.NewContext(ctx, &peer.Peer{
		AuthInfo: credentials.TLSInfo{
			State: tls.ConnectionState{
				VerifiedChains: [][]*x509.Certificate{
					{{Subject: pkix.Name{CommonName: "client@test-cluster"}}},
				},
			},
		},
	})
}

func TestSetRetentionPolicyRejectsInvalidPolicy(t *testing.T) {
	// nil connection ensures any write attempt would panic; an invalid policy
	// must be rejected before opening a WAL writer.
	impl := New(Options{Connection: nil})

	_, err := impl.SetRetentionPolicy(testClusterContext(t.Context()), &grpc.SetRetentionPolicyRequest{
		ClusterName: "test-cluster",
		RetentionPolicy: &grpc.RetentionPolicy{
			Tier1Policy: &grpc.TierRetentionPolicy{Latest: 2, RecoveryWindowDays: 7},
		},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("SetRetentionPolicy() code = %v (err=%v), want %v",
			status.Code(err), err, codes.InvalidArgument)
	}
}

var errTestRename = errors.New("rename failed")

// noRenameFs fails the rename that completes a written file.
type noRenameFs struct{ afero.Fs }

func (noRenameFs) Rename(_, _ string) error { return errTestRename }

func TestSetRetentionPolicyReportsCloseError(t *testing.T) {
	opts := repository.Options{FS: noRenameFs{afero.NewMemMapFs()}, Password: "test-password"}
	require.NoError(t, repository.Initialize(opts))
	conn, err := repository.Open(opts)
	require.NoError(t, err)
	t.Cleanup(conn.Close)

	_, err = New(Options{Connection: conn}).SetRetentionPolicy(
		testClusterContext(t.Context()),
		&grpc.SetRetentionPolicyRequest{
			ClusterName:     "test-cluster",
			RetentionPolicy: &grpc.RetentionPolicy{Tier1Policy: &grpc.TierRetentionPolicy{Latest: 1}},
		},
	)
	require.ErrorIs(t, err, errTestRename)
}
