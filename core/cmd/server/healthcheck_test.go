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
	"slices"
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
