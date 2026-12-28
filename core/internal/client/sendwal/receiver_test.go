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

package sendwal

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/jackc/pglogrepl"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cloudnative-pg/klio/core/internal/client/sendwal/buffer"
	"github.com/cloudnative-pg/klio/core/internal/wal"
)

type rejectedUpload struct {
	sent chan struct{}
	open bool
}

func (h *rejectedUpload) OpenWAL(context.Context, uint64) error {
	h.open = true
	return nil
}

func (h *rejectedUpload) HasWALFileOpened() bool { return h.open }

func (h *rejectedUpload) Write(_ context.Context, block []byte) (int, error) {
	close(h.sent)

	return len(block), nil
}

func (h *rejectedUpload) CloseWAL(context.Context) error {
	h.open = false
	return nil
}

func TestUploadFailureInterruptsIdleReplication(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	defer func() { _ = server.Close() }()
	cfg, err := pgconn.ParseConfig("host=localhost sslmode=disable")
	require.NoError(t, err)
	conn, err := pgconn.Construct(&pgconn.HijackedConn{Conn: client, Config: cfg})
	require.NoError(t, err)

	feedback := make(chan wal.Feedback, 1)
	handler := &rejectedUpload{sent: make(chan struct{})}
	const segmentSize = 1 << 24
	data := buffer.New(1, segmentSize, handler, 8192)

	// PostgreSQL sends one block, then no more WAL or keepalives.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	streamCtx, cancelStream := context.WithCancelCause(ctx)
	defer cancelStream(nil)
	done := make(chan error, 1)
	go func() {
		_, err := new(Process).manageWALStream(streamCtx, conn, data, feedback)
		done <- err
	}()

	backend := pgproto3.NewBackend(server, server)
	xlog := make([]byte, 25+8192)
	xlog[0] = pglogrepl.XLogDataByteID
	binary.BigEndian.PutUint64(xlog[1:], segmentSize)
	backend.Send(&pgproto3.CopyData{Data: xlog})
	require.NoError(t, backend.Flush())

	rejected := status.Error(codes.Aborted, "upload in progress")
	select {
	case <-handler.sent:
		cancelStream(rejected)
	case <-ctx.Done():
		t.Fatal("sender did not upload the first block")
	}

	select {
	case err := <-done:
		require.ErrorIs(t, err, rejected)
		require.False(t, handler.open)
	case <-ctx.Done():
		t.Fatal("sender did not exit after the upload was rejected")
	}
	require.NoError(t, ctx.Err())
}
