package compression

import (
	"bytes"
	"compress/gzip"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

type testConfig []string

func (c testConfig) Has(key string) bool {
	return key == "http.compression.encodings" && c != nil
}

func (c testConfig) UnmarshalKey(_ string, out any) error {
	*out.(*[]string) = c
	return nil
}

func TestInvalidEncodings(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  testConfig
		want string
	}{
		{"empty", testConfig{}, "at least one"},
		{"unknown", testConfig{"gzip", "deflate"}, "deflate"},
		{"duplicate", testConfig{"br", "zstd", "br"}, "duplicate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := new(Plugin).Init(tc.cfg)
			require.ErrorContains(t, err, "http.compression.encodings")
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cfg    testConfig
		accept string
		want   string
	}{
		{"default_order", nil, "gzip, br, zstd", "zstd"},
		{"brotli_before_gzip", nil, "gzip, br", "br"},
		{"quality_before_order", nil, "gzip;q=1, br;q=0.5, zstd;q=0.1", "gzip"},
		{"first_quality_per_name", nil, "gzip;q=0.2, br;q=0.5, gzip;q=1", "br"},
		{"first_refusal_per_name", nil, "br;q=0, br;q=1", ""},
		{"lowest_positive_quality", nil, "br;q=0.001, zstd;q=0", "br"},
		{"custom_order", testConfig{"gzip", "zstd", "br"}, "br, zstd, gzip", "gzip"},
		{"custom_order_lower_quality", testConfig{"gzip", "br"}, "gzip;q=0.4, br", "br"},
		{"disabled_zstd", testConfig{"br", "gzip"}, "zstd, br;q=0.2", "br"},
		{"disabled_gzip", testConfig{"zstd", "br"}, "gzip", ""},
		{"disabled_brotli", testConfig{"gzip"}, "br", ""},
		{"brotli_only", testConfig{"br"}, "zstd, gzip", ""},
		{"wildcard_excludes_zstd", nil, "zstd;q=0, *", "br"},
		{"wildcard_custom_order", testConfig{"gzip", "br"}, "*;q=0.8, br;q=0.5", "gzip"},
		{"wildcard_refused", nil, "*;q=0, identity", ""},
		{"case_insensitive", testConfig{"br"}, " BR ; q=0.8 ", "br"},
		{"none_acceptable", nil, "zstd;q=0, br;q=0, gzip;q=0", ""},
		{"unsupported", nil, "deflate", ""},
		{"identity", nil, "identity", ""},
		{"absent", nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := new(Plugin)
			require.NoError(t, p.Init(tc.cfg))
			body := strings.Repeat(tc.name+"\n", 256)
			h := p.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Add("Vary", "Origin")
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("ETag", `"source"`)
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				w.WriteHeader(http.StatusCreated)
				_, err := io.WriteString(w, body)
				require.NoError(t, err)
			}))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			if tc.accept != "" {
				req.Header.Set("Accept-Encoding", tc.accept)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			resp := rec.Result()
			defer func() { require.NoError(t, resp.Body.Close()) }()
			require.Equal(t, http.StatusCreated, resp.StatusCode)
			require.ElementsMatch(t, []string{"Origin", "Accept-Encoding"}, resp.Header.Values("Vary"))
			require.Equal(t, tc.want, resp.Header.Get("Content-Encoding"))
			if tc.want == "" {
				require.Equal(t, int64(len(body)), resp.ContentLength)
				require.Equal(t, "bytes", resp.Header.Get("Accept-Ranges"))
				require.Equal(t, `"source"`, resp.Header.Get("ETag"))
			} else {
				require.Empty(t, resp.Header.Get("Content-Length"))
				require.Empty(t, resp.Header.Get("Accept-Ranges"))
				require.Empty(t, resp.Header.Get("ETag"))
			}
			require.Equal(t, body, decode(t, resp.Body, tc.want))
		})
	}
}

func decode(t *testing.T, src io.Reader, encoding string) string {
	t.Helper()
	switch encoding {
	case "zstd":
		r, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1))
		require.NoError(t, err)
		defer r.Close()
		src = r
	case "br":
		src = brotli.NewReader(src)
	case "gzip":
		r, err := gzip.NewReader(src)
		require.NoError(t, err)
		defer func() { require.NoError(t, r.Close()) }()
		src = r
	case "":
	default:
		t.Fatalf("unexpected encoding %q", encoding)
	}
	body, err := io.ReadAll(src)
	require.NoError(t, err)
	return string(body)
}

func TestBrotliFlush(t *testing.T) {
	const first, last = "first payload\n", "last payload\n"
	p := new(Plugin)
	require.NoError(t, p.Init(testConfig{"br"}))
	rec := httptest.NewRecorder()
	h := p.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(w, first)
		require.NoError(t, err)
		require.NoError(t, http.NewResponseController(w).Flush())
		require.True(t, rec.Flushed)

		buf := make([]byte, len(first))
		_, err = io.ReadFull(brotli.NewReader(bytes.NewReader(rec.Body.Bytes())), buf)
		require.NoError(t, err)
		require.Equal(t, first, string(buf))
		_, err = io.WriteString(w, last)
		require.NoError(t, err)
	}))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "br")
	h.ServeHTTP(rec, req)
	require.Equal(t, "br", rec.Header().Get("Content-Encoding"))
	require.Equal(t, first+last, decode(t, rec.Body, "br"))
}

type disconnectedClient struct {
	*httptest.ResponseRecorder
}

func (disconnectedClient) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}

func TestBrotliClientDisconnect(t *testing.T) {
	p := new(Plugin)
	require.NoError(t, p.Init(testConfig{"br"}))
	h := p.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.WriteString(w, r.URL.Path)
		require.NoError(t, err)
		err = http.NewResponseController(w).Flush()
		if r.URL.Path == "/disconnect" {
			require.ErrorIs(t, err, io.ErrClosedPipe)
			return
		}
		require.NoError(t, err)
	}))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/disconnect", nil)
	req.Header.Set("Accept-Encoding", "br")
	h.ServeHTTP(disconnectedClient{httptest.NewRecorder()}, req)

	rec := httptest.NewRecorder()
	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/next", nil)
	req.Header.Set("Accept-Encoding", "br")
	h.ServeHTTP(rec, req)
	require.Equal(t, "/next", decode(t, rec.Body, "br"))
}

func TestResponseExclusions(t *testing.T) {
	const digest = "sha-256=:HRgB91PM2fpXlmxG82BYXK+DM3o5Sl8jjU5OfWAFeI0=:"
	p := new(Plugin)
	require.NoError(t, p.Init(testConfig(nil)))
	for _, tc := range []struct {
		name    string
		method  string
		size    int
		headers http.Header
	}{
		{"head", http.MethodHead, 2048, nil},
		{"empty", http.MethodGet, 0, nil},
		{"small", http.MethodGet, 1023, nil},
		{"range", http.MethodGet, 2048, http.Header{"Content-Range": {"bytes 0-2047/4096"}}},
		{"encoded", http.MethodGet, 2048, http.Header{"Content-Encoding": {"gzip"}}},
		{"image", http.MethodGet, 2048, http.Header{"Content-Type": {"image/jpeg"}}},
		{"content_digest", http.MethodGet, 2048, http.Header{"Content-Digest": {digest}}},
		{"repr_digest", http.MethodGet, 2048, http.Header{"Repr-Digest": {digest}}},
		{"trailer", http.MethodGet, 2048, http.Header{"Trailer": {"Server-Timing, content-digest"}}},
		{"worker_trailer", http.MethodGet, 2048, http.Header{http.TrailerPrefix + "Repr-Digest": {digest}}},
		{"etag_trailer", http.MethodGet, 2048, http.Header{"Trailer": {"ETag"}}},
		{"worker_etag_trailer", http.MethodGet, 2048, http.Header{http.TrailerPrefix + "ETag": {`"source"`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Repeat("x", tc.size)
			h := p.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				maps.Copy(w.Header(), tc.headers)
				_, err := io.WriteString(w, body)
				require.NoError(t, err)
			}))
			req := httptest.NewRequestWithContext(t.Context(), tc.method, "/", nil)
			req.Header.Set("Accept-Encoding", "br")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			resp := rec.Result()
			defer func() { require.NoError(t, resp.Body.Close()) }()
			require.Equal(t, tc.headers.Get("Content-Encoding"), resp.Header.Get("Content-Encoding"))
			require.Empty(t, resp.Header.Get("No-Gzip-Compression"))
			require.Equal(t, body, rec.Body.String())
		})
	}
}

func TestRequestBodyPassesThrough(t *testing.T) {
	p := new(Plugin)
	require.NoError(t, p.Init(testConfig(nil)))
	const body = "opaque request body"
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Accept-Encoding", "br")
	h := p.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		require.Equal(t, "gzip", r.Header.Get("Content-Encoding"))
		require.Equal(t, int64(len(body)), r.ContentLength)
		got, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, body, string(got))
	}))
	h.ServeHTTP(httptest.NewRecorder(), req)
}
