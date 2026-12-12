package compression_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/roadrunner-server/compression/v6"
	"github.com/roadrunner-server/config/v6"
	"github.com/roadrunner-server/endure/v2"
	httpPlugin "github.com/roadrunner-server/http/v6"
	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/logger/v6"
	"github.com/roadrunner-server/server/v6"
	"github.com/stretchr/testify/require"
)

var _ api.Middleware = (*compression.Plugin)(nil)

func TestInvalidYAMLSettings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
	}{
		{"empty_list", "[]"},
		{"map", "{br: true}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Plugin{
				Type:      "yaml",
				ReadInCfg: fmt.Appendf(nil, "http:\n  compression:\n    encodings: %s\n", tc.value),
			}
			require.NoError(t, cfg.Init())
			require.ErrorContains(t, new(compression.Plugin).Init(cfg), "http.compression.encodings")
		})
	}
}

func TestWorkerResponses(t *testing.T) {
	const (
		line     = "RoadRunner response.\n"
		defaults = "middleware: [compression]"
		custom   = `middleware: [compression]
  compression:
    encodings: [br, zstd]`
	)
	body := strings.Repeat(line, 128)
	for _, tc := range []struct {
		name     string
		settings string
		path     string
		accept   string
		encoding string
		want     string
	}{
		{"small_flush", defaults, "/small", "gzip, br", "br", line},
		{"stream", defaults, "/stream", "zstd;q=0.1, br", "br", body},
		{"worker_digest", defaults, "/digest", "br", "", body},
		{"worker_etag_trailer", defaults, "/etag", "br", "", body},
		{"configured_order", custom, "/", "gzip, zstd, br", "br", body},
		{"disabled_codec", custom, "/", "gzip", "", body},
		{"unselected_middleware", "middleware: []", "/", "br", "", body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := startHTTP(t, tc.settings)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost"+tc.path, nil)
			require.NoError(t, err)
			req.Header.Set("Accept-Encoding", tc.accept)
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer func() { require.NoError(t, resp.Body.Close()) }()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Equal(t, tc.encoding, resp.Header.Get("Content-Encoding"))

			var src io.Reader = resp.Body
			if tc.encoding == "br" {
				require.Contains(t, resp.Header.Values("Vary"), "Accept-Encoding")
				src = brotli.NewReader(src)
			}
			got, err := io.ReadAll(src)
			require.NoError(t, err)
			require.Equal(t, tc.want, string(got))
			switch tc.path {
			case "/digest":
				sum := sha256.Sum256(got)
				require.Equal(t, "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":", resp.Header.Get("Content-Digest"))
			case "/etag":
				require.Equal(t, `"source"`, resp.Trailer.Get("ETag"))
			}
		})
	}
}

func startHTTP(t *testing.T, settings string) *http.Client {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "http")
	cfg := &config.Plugin{
		Type: "yaml",
		ReadInCfg: fmt.Appendf(nil, `version: "3"
server:
  command: "php php_test_files/worker.php"
  relay: pipes
http:
  address: %q
  %s
  pool:
    num_workers: 1
    allocate_timeout: 10s
    destroy_timeout: 5s
logs:
  level: error
`, "unix://"+socket, settings),
	}
	container := endure.New(slog.LevelError, endure.GracefulShutdownTimeout(10*time.Second))
	require.NoError(t, container.RegisterAll(cfg, &logger.Plugin{}, &server.Plugin{}, &httpPlugin.Plugin{}, &compression.Plugin{}))
	require.NoError(t, container.Init())
	done := make(chan struct{})
	var wg sync.WaitGroup
	t.Cleanup(func() {
		err := container.Stop()
		close(done)
		wg.Wait()
		require.NoError(t, err)
	})
	results, err := container.Serve()
	require.NoError(t, err)
	wg.Go(func() {
		for {
			select {
			case result := <-results:
				if result == nil {
					return
				}
				t.Errorf("plugin %s: %v", result.VertexID, result.Error)
			case <-done:
				return
			}
		}
	})

	dialer := net.Dialer{Timeout: time.Second}
	require.Eventually(t, func() bool {
		conn, err := dialer.DialContext(t.Context(), "unix", socket)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 15*time.Second, 20*time.Millisecond, "HTTP server did not start")
	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}
}
