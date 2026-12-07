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

package opentelemetry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

func TestDetectAdditionalResourcesBuiltInDetectors(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_DETECTORS", "telemetry.sdk, os.type,process.executable.name")

	res, err := detectAdditionalResources(context.Background())
	require.NoError(t, err)
	require.NotNil(t, res)

	attrs := map[string]bool{}
	for _, kv := range res.Attributes() {
		attrs[string(kv.Key)] = true
	}
	require.True(t, attrs[string(semconv.TelemetrySDKNameKey)])
	require.True(t, attrs[string(semconv.OSTypeKey)])
	require.True(t, attrs[string(semconv.ProcessExecutableNameKey)])
}

func TestDetectAdditionalResourcesUnknownDetector(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_DETECTORS", "host,consul")

	res, err := detectAdditionalResources(context.Background())
	require.ErrorIs(t, err, ErrUnknownDetector)
	require.Nil(t, res)
}

func TestDetectAdditionalResourcesUnset(t *testing.T) {
	res, err := detectAdditionalResources(context.Background())
	require.NoError(t, err)
	require.Nil(t, res)
}
