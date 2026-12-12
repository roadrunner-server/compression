package compression

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	rrcontext "github.com/roadrunner-server/context"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/baggage"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestTracing(t *testing.T) {
	p := new(Plugin)
	require.NoError(t, p.Init(testConfig(nil)))
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	defer func() { require.NoError(t, tp.Shutdown(t.Context())) }()
	ctx, parent := tp.Tracer("test").Start(t.Context(), "parent")
	defer parent.End()
	bag, err := baggage.Parse("key=value")
	require.NoError(t, err)
	ctx = baggage.ContextWithBaggage(ctx, bag)
	ctx = context.WithValue(ctx, rrcontext.OtelTracerNameKey, "test")

	h := p.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		spans := recorder.Ended()
		require.Len(t, spans, 1)
		span := spans[0]
		require.Equal(t, "compression", span.Name())
		require.Equal(t, trace.SpanKindInternal, span.SpanKind())
		require.Equal(t, parent.SpanContext(), span.Parent())
		require.Equal(t, span.SpanContext(), trace.SpanContextFromContext(r.Context()))
		require.Contains(t, r.Header.Get("Traceparent"), span.SpanContext().SpanID().String())
		require.Contains(t, r.Header.Get("Uber-Trace-Id"), span.SpanContext().SpanID().String())
		require.Equal(t, "key=value", r.Header.Get("Baggage"))
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))
}
