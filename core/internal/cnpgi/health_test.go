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

package cnpgi

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
)

// shortTempDir returns a temporary directory with a short path, because the
// path of a Unix socket is limited to about a hundred characters.
func shortTempDir(t *testing.T) string {
	t.Helper()

	//nolint:usetesting // t.TempDir embeds the test name, exceeding the socket path limit.
	dir, err := os.MkdirTemp("", "klio")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}

// serveHealth starts a gRPC server that listens on the plugin socket in
// pluginPath and serves the given health service.
func serveHealth(t *testing.T, pluginPath string, health grpc_health_v1.HealthServer) {
	t.Helper()

	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "unix", filepath.Join(pluginPath, PluginName))
	require.NoError(t, err)

	server := grpc.NewServer()
	grpc_health_v1.RegisterHealthServer(server, health)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
}

func TestCheckHealth(t *testing.T) {
	t.Run("no plugin listening", func(t *testing.T) {
		require.Error(t, CheckHealth(t.Context(), t.TempDir()))
	})

	t.Run("plugin serving", func(t *testing.T) {
		pluginPath := shortTempDir(t)
		serveHealth(t, pluginPath, &healthServer{})

		require.NoError(t, CheckHealth(t.Context(), pluginPath))
	})

	t.Run("plugin not serving", func(t *testing.T) {
		pluginPath := shortTempDir(t)
		notServing := health.NewServer()
		notServing.SetServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)
		serveHealth(t, pluginPath, notServing)

		require.ErrorIs(t, CheckHealth(t.Context(), pluginPath), ErrPluginNotServing)
	})
}
