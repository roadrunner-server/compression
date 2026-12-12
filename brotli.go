package compression

import (
	"io"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/gzhttp/writer"
)

const brotliQuality = 3

var brotliWriters sync.Pool

type brotliWriter struct {
	*brotli.Writer
}

func newBrotliWriter(dst io.Writer, level int) writer.BrotliWriter {
	if w, ok := brotliWriters.Get().(*brotliWriter); ok {
		w.Reset(dst)
		return w
	}
	return &brotliWriter{brotli.NewWriterOptions(dst, brotli.WriterOptions{Quality: level, LGWin: 18})}
}

func (w *brotliWriter) Close() error {
	err := w.Writer.Close()
	brotliWriters.Put(w)
	return err
}
