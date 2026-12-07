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

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/cloudnative-pg/klio/core/internal/grpc"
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

func TestSetRetentionPolicyRejectsInvalidPolicy(t *testing.T) {
	ctx := peer.NewContext(context.Background(), &peer.Peer{
		AuthInfo: credentials.TLSInfo{
			State: tls.ConnectionState{
				VerifiedChains: [][]*x509.Certificate{
					{{Subject: pkix.Name{CommonName: "client@test-cluster"}}},
				},
			},
		},
	})

	// nil connection ensures any write attempt would panic; invalid policies
	// must be rejected before opening a WAL writer.
	impl := New(Options{Connection: nil})

	tests := []struct {
		name   string
		policy *grpc.RetentionPolicy
	}{
		{
			name: "negative latest",
			policy: &grpc.RetentionPolicy{
				Tier1Policy: &grpc.TierRetentionPolicy{Latest: -1},
			},
		},
		{
			name: "negative recovery window",
			policy: &grpc.RetentionPolicy{
				Tier2Policy: &grpc.TierRetentionPolicy{RecoveryWindowDays: -1},
			},
		},
		{
			name: "latest and recovery window together",
			policy: &grpc.RetentionPolicy{
				Tier1Policy: &grpc.TierRetentionPolicy{Latest: 2, RecoveryWindowDays: 7},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := impl.SetRetentionPolicy(ctx, &grpc.SetRetentionPolicyRequest{
				ClusterName:     "test-cluster",
				RetentionPolicy: tt.policy,
			})
			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("SetRetentionPolicy() code = %v (err=%v), want %v",
					status.Code(err), err, codes.InvalidArgument)
			}
		})
	}
}
