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
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

func TestCheckHealth(t *testing.T) {
	pluginPath := t.TempDir()

	t.Run("no plugin listening", func(t *testing.T) {
		require.Error(t, CheckHealth(t.Context(), pluginPath))
	})

	t.Run("plugin serving", func(t *testing.T) {
		var lc net.ListenConfig
		listener, err := lc.Listen(t.Context(), "unix", filepath.Join(pluginPath, PluginName))
		require.NoError(t, err)

		server := grpc.NewServer()
		addHealthCheck(server)
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(server.Stop)

		require.NoError(t, CheckHealth(t.Context(), pluginPath))
	})
}
