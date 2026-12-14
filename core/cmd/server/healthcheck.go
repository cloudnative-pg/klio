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
	"fmt"
	"net"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// healthcheckDialTimeout bounds each connection attempt of the health check.
const healthcheckDialTimeout = time.Second

// endpoint is a server endpoint the health check connects to.
type endpoint struct {
	network string
	address string
}

// healthcheckCmd checks that every endpoint of a running Klio server
// accepts connections. It is meant to be used as a startup probe:
// the endpoints open only once the server has finished initializing
// (see the phases in startCmd and the end of runServer).
//
//nolint:gochecknoglobals
var healthcheckCmd = &cobra.Command{
	Use:   "healthcheck",
	Short: "Checks that every endpoint of a running Klio server accepts connections",
	RunE: func(cmd *cobra.Command, _ []string) error {
		var configuration config.ServerConfig
		if err := viper.Unmarshal(&configuration); err != nil {
			return fmt.Errorf("could not unmarshal configuration: %w", err)
		}

		tier1Enabled, err := cmd.Flags().GetBool("tier1")
		if err != nil {
			return fmt.Errorf("failed to read tier1 flag: %w", err)
		}

		tier2Enabled, err := cmd.Flags().GetBool("tier2")
		if err != nil {
			return fmt.Errorf("failed to read tier2 flag: %w", err)
		}

		adminSocketPath, err := cmd.Flags().GetString("socket-path")
		if err != nil {
			return fmt.Errorf("failed to read socketPath flag: %w", err)
		}

		return checkEndpoints(
			cmd.Context(),
			serverEndpoints(&configuration, tier1Enabled, tier2Enabled, adminSocketPath),
		)
	},
}

// serverEndpoints returns the endpoints a server with the given configuration
// and enabled tiers listens on.
func serverEndpoints(cfg *config.ServerConfig, tier1, tier2 bool, adminSocketPath string) []endpoint {
	endpoints := []endpoint{{network: "unix", address: adminSocketPath}}
	if tier1 {
		endpoints = append(endpoints,
			endpoint{network: "tcp", address: cfg.Tier1.Base.ListenAddress},
			endpoint{network: "tcp", address: cfg.Tier1.Wal.ListenAddress},
		)
	}
	if tier2 {
		endpoints = append(endpoints,
			endpoint{network: "tcp", address: cfg.Tier2.BaseListenAddress},
			endpoint{network: "tcp", address: cfg.Tier2.WALListenAddress},
		)
	}

	return endpoints
}

// checkEndpoints opens and closes a connection to each endpoint, failing on
// the first one that does not accept it.
func checkEndpoints(ctx context.Context, endpoints []endpoint) error {
	dialer := net.Dialer{Timeout: healthcheckDialTimeout}
	for _, e := range endpoints {
		conn, err := dialer.DialContext(ctx, e.network, e.address)
		if err != nil {
			return fmt.Errorf("while connecting to %s %s: %w", e.network, e.address, err)
		}
		_ = conn.Close()
	}

	return nil
}

//nolint:gochecknoinits
func init() {
	addServerFlags(healthcheckCmd)
	ServerCmd.AddCommand(healthcheckCmd)
}
