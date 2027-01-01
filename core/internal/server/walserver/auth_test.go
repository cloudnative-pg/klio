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
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func testClusterContext(ctx context.Context, name string) context.Context {
	cert := &x509.Certificate{Subject: pkix.Name{CommonName: "client@" + name}}
	return peer.NewContext(ctx, &peer.Peer{AuthInfo: credentials.TLSInfo{
		State: tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}},
	}})
}

func TestAuthorizeClusterName(t *testing.T) {
	ctx := testClusterContext(t.Context(), "team.db")
	require.NoError(t, authorizeClusterName(ctx, "team.db"))
	require.Equal(t, codes.PermissionDenied, status.Code(authorizeClusterName(ctx, "team-db")))

	for _, name := range []string{"", ".", "..", "_cluster", "team/db", "clusté"} {
		err := authorizeClusterName(testClusterContext(t.Context(), name), name)
		require.Equal(t, codes.InvalidArgument, status.Code(err), "cluster name %q", name)
	}
}
