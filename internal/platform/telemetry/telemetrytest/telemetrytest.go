// Package telemetrytest records what a test's code sends as telemetry, in
// memory, so a test can look at its spans and its metrics.
package telemetrytest

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// OpenTelemetry's globals can be set once for good: code that asked for a
// tracer or a meter before keeps the first ones. So the test binary gets one
// of each, and each test swaps in its own recorder and sampler behind them.
var (
	once     sync.Once
	recorder atomic.Pointer[tracetest.SpanRecorder]
	sampler  atomic.Pointer[sdktrace.Sampler]
	reader   = sdkmetric.NewManualReader()
)

func install() {
	once.Do(func() {
		otel.SetTracerProvider(sdktrace.NewTracerProvider(
			sdktrace.WithSampler(swapped{}), sdktrace.WithSpanProcessor(forward{})))
		otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
		otel.SetTextMapPropagator(propagation.TraceContext{})
	})
}

// Spans records every span the test's code ends, in place of the collector,
// until the test is over. Every new trace is kept, unless keep says otherwise.
// A test that uses it can't run in parallel with another that does.
func Spans(t *testing.T, keep ...sdktrace.Sampler) *tracetest.SpanRecorder {
	t.Helper()
	install()
	rec := tracetest.NewSpanRecorder()
	s := sdktrace.AlwaysSample()
	if len(keep) > 0 {
		s = keep[0]
	}
	recorder.Store(rec)
	sampler.Store(&s)
	t.Cleanup(func() { recorder.CompareAndSwap(rec, nil) })
	return rec
}

// Metrics reads the test's metrics on demand, in place of the collector.
func Metrics(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()
	install()
	return reader
}

// forward hands every span to the recorder of the test that's running.
type forward struct{}

func (forward) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) {
	if rec := recorder.Load(); rec != nil {
		rec.OnStart(ctx, s)
	}
}

func (forward) OnEnd(s sdktrace.ReadOnlySpan) {
	if rec := recorder.Load(); rec != nil {
		rec.OnEnd(s)
	}
}

func (forward) Shutdown(context.Context) error   { return nil }
func (forward) ForceFlush(context.Context) error { return nil }

// swapped samples the way the running test asked.
type swapped struct{}

func (swapped) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	if s := sampler.Load(); s != nil {
		return (*s).ShouldSample(p)
	}
	return sdktrace.AlwaysSample().ShouldSample(p)
}

func (swapped) Description() string { return "the running test's sampler" }

// Gauge is the value the gauge called name has right now, for the series
// whose attributes include want.
func Gauge(t *testing.T, reader *sdkmetric.ManualReader, name string, want ...attribute.KeyValue) float64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			switch g := m.Data.(type) {
			case metricdata.Gauge[float64]:
				for _, p := range g.DataPoints {
					if has(p.Attributes, want) {
						return p.Value
					}
				}
			case metricdata.Gauge[int64]:
				for _, p := range g.DataPoints {
					if has(p.Attributes, want) {
						return float64(p.Value)
					}
				}
			}
		}
	}
	t.Fatalf("no %s with %v", name, want)
	return 0
}

func has(set attribute.Set, want []attribute.KeyValue) bool {
	for _, kv := range want {
		if v, ok := set.Value(kv.Key); !ok || v != kv.Value {
			return false
		}
	}
	return true
}

// Personal data that must never be in telemetry: an email address, a bearer
// token, a JWT, a session cookie.
var personal = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[a-z]{2,}|Bearer |eyJ[A-Za-z0-9_-]{8,}|pulse_session`)

// Clean fails the test if any recorded span, or any event on one, has an
// attribute that looks like personal data.
func Clean(t *testing.T, spans []sdktrace.ReadOnlySpan) {
	t.Helper()
	for _, s := range spans {
		attrs := s.Attributes()
		for _, e := range s.Events() {
			attrs = append(attrs, e.Attributes...)
		}
		for _, kv := range attrs {
			if v := fmt.Sprint(kv.Value.AsInterface()); personal.MatchString(v) {
				t.Errorf("span %q carries %s = %q", s.Name(), kv.Key, v)
			}
		}
	}
}

// Personal says whether s looks like personal data, for checking log lines.
func Personal(s string) bool {
	return personal.MatchString(s)
}
