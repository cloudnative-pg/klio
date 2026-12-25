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

package grpcclient

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	klioGRPC "github.com/cloudnative-pg/klio/core/internal/grpc"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// fakeGetStream returns its results, then io.EOF.
type fakeGetStream struct {
	grpc.ClientStream

	results []*klioGRPC.GetResult
}

func (s *fakeGetStream) Recv() (*klioGRPC.GetResult, error) {
	if len(s.results) == 0 {
		return nil, io.EOF
	}

	result := s.results[0]
	s.results = s.results[1:]

	return result, nil
}

// fakeGetClient serves every Get request with the same results.
type fakeGetClient struct {
	klioGRPC.WALClient

	results []*klioGRPC.GetResult
}

func (c *fakeGetClient) Get(
	context.Context,
	*klioGRPC.GetRequest,
	...grpc.CallOption,
) (grpc.ServerStreamingClient[klioGRPC.GetResult], error) {
	return &fakeGetStream{results: c.results}, nil
}

func TestGetWALStreamingPartial(t *testing.T) {
	const segmentSize = 16

	connection := &Connection{
		WALClient: &fakeGetClient{results: []*klioGRPC.GetResult{
			{WalBlock: []byte("abc"), SegmentSize: segmentSize},
			{WalBlock: []byte("de"), SegmentSize: segmentSize},
		}},
		clientConfig: &config.ClientConfig{ClusterName: "cluster-example"},
	}

	var out bytes.Buffer
	received, err := connection.GetWALStreaming(t.Context(), "000000010000000000000001.partial", &out)
	require.NoError(t, err)

	// The partial is padded with zeros, which do not count as received.
	assert.Equal(t, 5, received)
	assert.Equal(t, append([]byte("abcde"), make([]byte, segmentSize-5)...), out.Bytes())
}
