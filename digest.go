package compression

import (
	"net/http"
	"strings"

	"github.com/klauspost/compress/gzhttp"
)

// Preserve the optional interfaces on both compression writers.
func preserveDigests(w http.ResponseWriter) http.ResponseWriter {
	switch w := w.(type) {
	case *gzhttp.GzipResponseWriter:
		return digestWriter{w}
	case gzhttp.GzipResponseWriterWithCloseNotify:
		return notifyingDigestWriter{w}
	default:
		return w
	}
}

type digestWriter struct{ *gzhttp.GzipResponseWriter }
type notifyingDigestWriter struct {
	gzhttp.GzipResponseWriterWithCloseNotify
}

func (w notifyingDigestWriter) Write(p []byte) (int, error) {
	return digestWriter{w.GzipResponseWriter}.Write(p)
}

// Keep the bytes that the worker used for its digest.
// See https://www.rfc-editor.org/rfc/rfc9530.html#section-1.2.
func (w digestWriter) Write(p []byte) (int, error) {
	if h := w.Header(); h.Get("Content-Encoding") == "" && hasDigest(h) {
		h.Set(gzhttp.HeaderNoCompression, "1")
	}
	return w.GzipResponseWriter.Write(p)
}

func hasDigest(h http.Header) bool {
	for key := range h {
		if isDigest(strings.TrimPrefix(key, http.TrailerPrefix)) {
			return true
		}
	}
	for _, line := range h.Values("Trailer") {
		for name := range strings.SplitSeq(line, ",") {
			if isDigest(strings.TrimSpace(name)) {
				return true
			}
		}
	}
	return false
}

func isDigest(name string) bool {
	return strings.EqualFold(name, "Content-Digest") || strings.EqualFold(name, "Repr-Digest")
}
