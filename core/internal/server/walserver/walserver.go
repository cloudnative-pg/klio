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
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/cloudnative-pg/machinery/pkg/log"
	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"

	klioGRPC "github.com/cloudnative-pg/klio/core/internal/grpc"
	"github.com/cloudnative-pg/klio/core/internal/opentelemetry"
	"github.com/cloudnative-pg/klio/core/internal/queue"
	"github.com/cloudnative-pg/klio/core/internal/repository"
	"github.com/cloudnative-pg/klio/core/internal/wal"
	"github.com/cloudnative-pg/klio/core/pkg/config"
)

// A client that disappears without closing its connection, as when its node is
// lost, keeps its Put call open, and no other client can write that WAL file.
// The keepalive ends such a call within keepaliveTime + keepaliveTimeout.
const (
	keepaliveTime    = 10 * time.Second
	keepaliveTimeout = 10 * time.Second
)

// Start starts a WAL server.
func Start(
	ctx context.Context,
	repoConnection *repository.Connection,
	walServerConfiguration *config.WalServerConfig,
	tlsConfiguration *config.TLSConfig,
	queueURL string,
	tier opentelemetry.Tier,
) error {
	logger := log.FromContext(ctx)

	// Fail fast on unreadable or invalid TLS files. Afterwards the
	// configuration is rebuilt on every handshake (see below), so
	// rotations take effect without restarting the server.
	if _, err := loadTLSConfig(tlsConfiguration); err != nil {
		return fmt.Errorf("invalid TLS configuration: %w", err)
	}

	// Starts the WAL server
	opts := []grpc.ServerOption{
		grpc.Creds(credentials.NewTLS(newReloadingTLSConfig(ctx, tlsConfiguration))),
		grpc.InitialConnWindowSize(wal.GRPCInitialConnWindowSizeBytes),
		grpc.InitialWindowSize(wal.GRPCInitialWindowSizeBytes),
		grpc.ReadBufferSize(wal.GRPCSocketBufferSizeBytes),
		grpc.WriteBufferSize(wal.GRPCSocketBufferSizeBytes),
		grpc.MaxRecvMsgSize(wal.MaxGRPCMessageSizeBytes),
		grpc.MaxSendMsgSize(wal.MaxGRPCMessageSizeBytes),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			Time:    keepaliveTime,
			Timeout: keepaliveTimeout,
		}),
	}

	var queueConnection *queue.Conn
	if queueURL != "" {
		natsConnection, err := nats.Connect(
			queueURL,
			nats.RetryOnFailedConnect(true),
			nats.ReconnectWait(1*time.Second),
		)
		if err != nil {
			return fmt.Errorf("error while connecting to the NATS server: %w", err)
		}
		defer natsConnection.Close()

		if queueConnection, err = queue.New(ctx, natsConnection); err != nil {
			return fmt.Errorf("error while setting up the queue: %w", err)
		}

		logger.Info("NATS server available", "address", queueURL)
	}

	server := grpc.NewServer(opts...)
	klioGRPC.RegisterWALServer(
		server,
		New(
			Options{
				Connection: repoConnection,
				ReadOnly:   false,
				Queue:      queueConnection,
				Tier:       tier,
			},
		),
	)

	// Listen only once the server is ready to serve: the startup probe
	// takes an open port as the sign that initialization is complete.
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", walServerConfiguration.ListenAddress)
	if err != nil {
		return fmt.Errorf("cannot listen on TCP socket: %w", err)
	}

	go func() {
		// Wait for context cancellation
		<-ctx.Done()

		// Trigger graceful shutdown
		server.GracefulStop()
	}()

	if err := server.Serve(listener); !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("error while running server: %w", err)
	}

	return nil
}

// newReloadingTLSConfig returns the WAL server TLS configuration. It is
// rebuilt on every handshake so that certificate and CA rotations take
// effect without restarting the server: GetConfigForClient re-reads the
// identity and trust-bundle files for each new connection. A rebuild
// failure fails that handshake closed; the error is logged server-side so
// a broken rotation is visible here as well as in the client's logs.
func newReloadingTLSConfig(ctx context.Context, tlsConfiguration *config.TLSConfig) *tls.Config {
	logger := log.FromContext(ctx)

	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			reloaded, err := loadTLSConfig(tlsConfiguration)
			if err != nil {
				logger.Error(err, "Failed to reload TLS configuration, rejecting handshake")
				return nil, err
			}

			return reloaded, nil
		},
	}
}

// loadTLSConfig builds a TLS configuration from the files referenced by
// tlsConfiguration, reading them fresh on every call. It backs the
// GetConfigForClient callback, so rotated certificates and CA bundles
// are picked up by new handshakes without restarting the server.
func loadTLSConfig(tlsConfiguration *config.TLSConfig) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(
		tlsConfiguration.TLSCert,
		tlsConfiguration.TLSKey,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load server key pair: %w", err)
	}

	clientCAPem, err := os.ReadFile(tlsConfiguration.ClientCACertFile)
	if err != nil {
		return nil, fmt.Errorf("while reading Client CA certificate file: %w", err)
	}

	clientCAPool := x509.NewCertPool()
	if !clientCAPool.AppendCertsFromPEM(clientCAPem) {
		return nil, ErrParsingClientCACertificate
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    clientCAPool,
	}, nil
}
