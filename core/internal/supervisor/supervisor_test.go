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

package supervisor

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestStopAfterPendingStart verifies that a stop wins over a start request that
// the supervisor loop has not handled yet, that a later start is honored, and
// that a second request does not start another process.
func TestStopAfterPendingStart(t *testing.T) {
	service := NewService(&Definition{Exec: "sleep", Args: []string{"60"}})

	require.NoError(t, service.StartProcess(t.Context()))
	require.NoError(t, service.EnsureProcessStopped(t.Context(), errors.New("demoted")))
	service.internalStartProcess(t.Context())
	require.False(t, service.IsProcessRunning())

	require.NoError(t, service.StartProcess(t.Context()))
	service.internalStartProcess(t.Context())
	require.True(t, service.IsProcessRunning())

	started := service.StartTime
	service.internalStartProcess(t.Context())
	require.Equal(t, started, service.StartTime)

	// A child that outlives the test binary makes "go test" fail.
	require.NoError(t, service.StopProcess(t.Context(), errors.New("end of the test")))
	require.Eventually(t, func() bool { return !service.IsProcessRunning() }, 5*time.Second, 10*time.Millisecond)
}

// TestAutomaticRestart verifies that a process that exited on its own is
// restarted, unless a stop was requested after it exited.
func TestAutomaticRestart(t *testing.T) {
	service := NewService(&Definition{Exec: "false", AutoRestart: true})

	require.NoError(t, service.StartProcess(t.Context()))
	<-service.startRequests
	service.internalStartProcess(t.Context())
	require.Eventually(t, func() bool { return !service.IsProcessRunning() }, 5*time.Second, 10*time.Millisecond)

	service.triggerRestartWhenNeeded(t.Context())
	require.Len(t, service.startRequests, 1)
	<-service.startRequests

	require.NoError(t, service.EnsureProcessStopped(t.Context(), errors.New("demoted")))
	service.triggerRestartWhenNeeded(t.Context())
	require.Empty(t, service.startRequests)
}
