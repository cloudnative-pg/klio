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
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/cloudnative-pg/klio/core/internal/grpc"
	"github.com/cloudnative-pg/klio/core/internal/repository"
)

const (
	testSegmentSize = 1 << 20
	testWALName     = "000000020000000000000005"
	testNextWALName = "000000020000000000000006"
)

// putStream is the server side of a Put call. Closing blocks ends the stream.
type putStream struct {
	grpc.WAL_PutServer

	ctx     context.Context //nolint:containedctx
	blocks  chan *grpc.PutRequest
	flushed chan uint64
	done    chan error
}

func startPut(t *testing.T, server *Implementation) *putStream {
	t.Helper()

	certificate := &x509.Certificate{Subject: pkix.Name{CommonName: "klio@cluster"}}
	stream := &putStream{
		ctx: peer.NewContext(t.Context(), &peer.Peer{AuthInfo: credentials.TLSInfo{
			State: tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{certificate}}},
		}}),
		blocks:  make(chan *grpc.PutRequest, 1),
		flushed: make(chan uint64, 16),
		done:    make(chan error, 1),
	}
	go func() { stream.done <- server.Put(stream) }()

	return stream
}

func (s *putStream) Context() context.Context { return s.ctx }

func (s *putStream) Recv() (*grpc.PutRequest, error) {
	request, ok := <-s.blocks
	if !ok {
		return nil, io.EOF
	}

	return request, nil
}

func (s *putStream) Send(result *grpc.PutResult) error {
	s.flushed <- result.GetFlushLsn()
	return nil
}

func (s *putStream) sendBlock(walName string, block []byte) {
	s.blocks <- &grpc.PutRequest{
		ClusterName: "cluster",
		WalName:     walName,
		SegmentSize: testSegmentSize,
		WalBlock:    block,
	}
}

func (s *putStream) waitFlushed(t *testing.T, position uint64) {
	t.Helper()

	for flushed := range s.flushed {
		if flushed == position {
			return
		}
	}
}

// TestPutAllowsOneWriterPerFile verifies that a second client cannot damage a
// WAL file while the first one is writing it, and that the file can be written
// again once the first client is gone.
func TestPutAllowsOneWriterPerFile(t *testing.T) {
	opts := repository.Options{FS: afero.NewMemMapFs(), Password: "password"}
	require.NoError(t, repository.Initialize(opts))
	conn, err := repository.Open(opts)
	require.NoError(t, err)
	server := New(Options{Connection: conn})

	segment := bytes.Repeat([]byte("0123456789abcdef"), testSegmentSize/16)
	const half = testSegmentSize / 2

	// The first client goes away in the middle of the segment.
	gone := startPut(t, server)
	gone.sendBlock(testWALName, segment[:half])
	gone.waitFlushed(t, half)
	close(gone.blocks)
	require.NoError(t, <-gone.done)

	first := startPut(t, server)
	first.sendBlock(testWALName, segment[:half])
	first.waitFlushed(t, half)

	second := startPut(t, server)
	second.sendBlock(testWALName, segment[:half/2])
	close(second.blocks)
	require.Equal(t, codes.Aborted, status.Code(<-second.done))

	// The refused client did not release the file held by the first one.
	third := startPut(t, server)
	third.sendBlock(testWALName, segment[:half/2])
	close(third.blocks)
	require.Equal(t, codes.Aborted, status.Code(<-third.done))

	// The server writes this name to the same file on disk.
	partial := startPut(t, server)
	partial.sendBlock(testWALName+".partial", segment[:half/2])
	close(partial.blocks)
	require.Equal(t, codes.Aborted, status.Code(<-partial.done))

	// Another file is not affected.
	next := startPut(t, server)
	next.sendBlock(testNextWALName, segment)
	close(next.blocks)
	require.NoError(t, <-next.done)

	first.sendBlock(testWALName, segment[half:])
	close(first.blocks)
	require.NoError(t, <-first.done)

	require.Equal(t, segment, readWAL(t, conn, testWALName))
}

func readWAL(t *testing.T, conn *repository.Connection, walName string) []byte {
	t.Helper()

	reader, err := repository.NewReader(conn, "cluster", walName, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, reader.Close()) }()

	var content []byte
	for {
		block, err := reader.ReadBlock(t.Context())
		if errors.Is(err, io.EOF) {
			return content
		}
		require.NoError(t, err)
		content = append(content, block...)
	}
}
