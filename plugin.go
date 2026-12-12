// Package compression provides HTTP response compression for RoadRunner.
package compression

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/klauspost/compress/gzhttp"
	"github.com/klauspost/compress/gzhttp/writer"
	rrcontext "github.com/roadrunner-server/context"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	jprop "go.opentelemetry.io/contrib/propagators/jaeger"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.20.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	PluginName   = "compression"
	encodingsKey = "http." + PluginName + ".encodings"
)

type Configurer interface {
	Has(name string) bool
	UnmarshalKey(name string, out any) error
}

type Plugin struct {
	prop    propagation.TextMapPropagator
	wrapper func(http.Handler) http.HandlerFunc
}

func (p *Plugin) Init(cfg Configurer) error {
	order, err := encodingOrder(cfg)
	if err != nil {
		return fmt.Errorf("%s: %w", encodingsKey, err)
	}

	var br writer.BrotliWriterFactory
	if slices.Contains(order, gzhttp.EncodingBrotli) {
		br = writer.BrotliWriterFactory{
			Levels: func() (int, int) { return brotliQuality, brotliQuality },
			New:    newBrotliWriter,
		}
	}

	// EncodingPreference breaks ties. It leaves unlisted encodings enabled.
	wrapper, err := gzhttp.NewWrapper(
		gzhttp.EncodingPreference(order...),
		gzhttp.EnableZstd(slices.Contains(order, gzhttp.EncodingZstd)),
		gzhttp.EnableGzip(slices.Contains(order, gzhttp.EncodingGzip)),
		gzhttp.BrotliImplementation(br),
		gzhttp.BrotliCompressionLevel(brotliQuality),
		gzhttp.AcceptWildcards(true),
		gzhttp.SuffixETag("-gzip"), // gzhttp replaces gzip with the selected encoding.
	)
	if err != nil {
		return err
	}
	p.wrapper = wrapper
	p.prop = propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}, jprop.Jaeger{})
	return nil
}

func encodingOrder(cfg Configurer) ([]gzhttp.Encoding, error) {
	if !cfg.Has(encodingsKey) {
		return []gzhttp.Encoding{gzhttp.EncodingZstd, gzhttp.EncodingBrotli, gzhttp.EncodingGzip}, nil
	}

	var names []string
	if err := cfg.UnmarshalKey(encodingsKey, &names); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("specify at least one encoding")
	}

	order := make([]gzhttp.Encoding, len(names))
	for i, name := range names {
		switch name {
		case "zstd":
			order[i] = gzhttp.EncodingZstd
		case "br":
			order[i] = gzhttp.EncodingBrotli
		case "gzip":
			order[i] = gzhttp.EncodingGzip
		default:
			return nil, fmt.Errorf("unknown encoding %q (expected zstd, br or gzip)", name)
		}
		if slices.Contains(order[:i], order[i]) {
			return nil, fmt.Errorf("duplicate encoding %q", name)
		}
	}
	return order, nil
}

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return p.wrapper(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := r.Context().Value(rrcontext.OtelTracerNameKey).(string); ok {
			tp := trace.SpanFromContext(r.Context()).TracerProvider()
			ctx, span := tp.Tracer(name, trace.WithSchemaURL(semconv.SchemaURL),
				trace.WithInstrumentationVersion(otelhttp.Version)).
				Start(r.Context(), PluginName, trace.WithSpanKind(trace.SpanKindInternal))
			p.prop.Inject(ctx, propagation.HeaderCarrier(r.Header))
			r = r.WithContext(ctx)
			span.End()
		}
		next.ServeHTTP(w, r)
	}))
}

func (p *Plugin) Name() string {
	return PluginName
}
