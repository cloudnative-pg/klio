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
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cloudnative-pg/klio/core/pkg/config"
)

func TestServerEndpoints(t *testing.T) {
	cfg := &config.ServerConfig{
		Tier1: config.Tier1Config{
			Base: config.BaseServerConfig{ListenAddress: "0.0.0.0:11515"},
			Wal:  config.WalServerConfig{ListenAddress: "0.0.0.0:12000"},
		},
		Tier2: config.Tier2Config{
			BaseListenAddress: "0.0.0.0:11516",
			WALListenAddress:  "0.0.0.0:12001",
		},
	}

	admin := endpoint{network: "unix", address: "/tmp/.klio-admin"}
	tier1 := []endpoint{{network: "tcp", address: "0.0.0.0:11515"}, {network: "tcp", address: "0.0.0.0:12000"}}
	tier2 := []endpoint{{network: "tcp", address: "0.0.0.0:11516"}, {network: "tcp", address: "0.0.0.0:12001"}}

	testCases := []struct {
		name         string
		tier1, tier2 bool
		want         []endpoint
	}{
		{name: "tier1 only", tier1: true, want: slices.Concat([]endpoint{admin}, tier1)},
		{name: "tier2 only", tier2: true, want: slices.Concat([]endpoint{admin}, tier2)},
		{name: "both tiers", tier1: true, tier2: true, want: slices.Concat([]endpoint{admin}, tier1, tier2)},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := serverEndpoints(cfg, tc.tier1, tc.tier2, admin.address)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckEndpoints(t *testing.T) {
	var lc net.ListenConfig

	tcpListener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcpListener.Close() })

	unixListener, err := lc.Listen(t.Context(), "unix", filepath.Join(t.TempDir(), "admin"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unixListener.Close() })

	closedListener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := endpoint{network: "tcp", address: closedListener.Addr().String()}
	_ = closedListener.Close()

	open := []endpoint{
		{network: "unix", address: unixListener.Addr().String()},
		{network: "tcp", address: tcpListener.Addr().String()},
	}

	t.Run("every endpoint open", func(t *testing.T) {
		if err := checkEndpoints(t.Context(), open); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("one endpoint closed", func(t *testing.T) {
		err := checkEndpoints(t.Context(), slices.Concat(open, []endpoint{closed}))
		if err == nil {
			t.Fatal("expected an error for the closed endpoint")
		}
		if !strings.Contains(err.Error(), closed.address) {
			t.Fatalf("error %q does not name the closed endpoint %s", err, closed.address)
		}
	})
}
