package compression

import (
	"maps"
	"net/http"
	"strings"

	"github.com/klauspost/compress/gzhttp"
)

// Preserve the optional interfaces on both compression writers.
func preserveIntegrity(w http.ResponseWriter) http.ResponseWriter {
	switch w := w.(type) {
	case *gzhttp.GzipResponseWriter:
		return integrityWriter{w}
	case gzhttp.GzipResponseWriterWithCloseNotify:
		return notifyingIntegrityWriter{w}
	default:
		return w
	}
}

type integrityWriter struct{ *gzhttp.GzipResponseWriter }
type notifyingIntegrityWriter struct {
	gzhttp.GzipResponseWriterWithCloseNotify
}

func (w notifyingIntegrityWriter) Write(p []byte) (int, error) {
	return integrityWriter{w.GzipResponseWriter}.Write(p)
}

// Keep the bytes that the worker used for a digest or a trailer ETag.
// See https://www.rfc-editor.org/rfc/rfc9530.html#section-1.2.
func (w integrityWriter) Write(p []byte) (int, error) {
	if h := w.Header(); h.Get("Content-Encoding") == "" && needsOriginalBody(h) {
		h.Set(gzhttp.HeaderNoCompression, "1")
	}
	return w.GzipResponseWriter.Write(p)
}

func needsOriginalBody(h http.Header) bool {
	for key := range maps.Keys(h) {
		name, trailer := strings.CutPrefix(key, http.TrailerPrefix)
		if protectsBody(name, trailer) {
			return true
		}
	}
	for _, line := range h.Values("Trailer") {
		for name := range strings.SplitSeq(line, ",") {
			if protectsBody(strings.TrimSpace(name), true) {
				return true
			}
		}
	}
	return false
}

func protectsBody(name string, trailer bool) bool {
	// DropETag removes a regular ETag before compression. Trailers arrive later.
	return strings.EqualFold(name, "Content-Digest") || strings.EqualFold(name, "Repr-Digest") ||
		trailer && strings.EqualFold(name, "ETag")
}
