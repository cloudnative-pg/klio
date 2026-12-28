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
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/cloudnative-pg/klio/core/internal/grpc"
	"github.com/cloudnative-pg/klio/core/internal/wal"
)

type endingPutStream struct {
	grpc.WAL_PutClient

	ack *grpc.PutResult
	err error
}

func (s *endingPutStream) Recv() (*grpc.PutResult, error) {
	if s.ack != nil {
		ack := s.ack
		s.ack = nil

		return ack, nil
	}

	return nil, s.err
}

func (s *endingPutStream) CloseSend() error { return nil }

func TestUploadFailureNotifiesIdleSender(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	rejected := status.Error(codes.Aborted, "upload in progress")
	feedback := make(chan wal.Feedback, 2)
	stream := &grpcWALStream{
		innerStream: &endingPutStream{
			ack: &grpc.PutResult{WriteLsn: 8192, FlushLsn: 4096},
			err: rejected,
		},
		feedbackChannel: feedback,
	}
	stream.startFeedbackReader(cancel)

	select {
	case <-ctx.Done():
		require.ErrorIs(t, context.Cause(ctx), rejected)
	case <-time.After(5 * time.Second):
		t.Fatal("upload failure not reported before the next send or close")
	}
	require.ErrorIs(t, stream.Close(t.Context()), rejected)
	require.Len(t, feedback, 1)
	require.Equal(t, wal.Feedback{WriteLSN: 8192, FlushLSN: 4096, ReplayLSN: 4096}, <-feedback)
}
