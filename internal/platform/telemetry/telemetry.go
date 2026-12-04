// Package telemetry sends a service's traces, metrics and logs to one
// collector, over OTLP. It's set up here, once, and every service gets it by
// starting the way it already starts.
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"

	"github.com/dev-marker/pulse/internal/platform/config"
)

// Every is how often a service's metrics are read and sent.
const Every = 10 * time.Second

// Start sends the service's telemetry to the collector at cfg.TelemetryURL,
// and returns what flushes it when the service stops. Without a collector it
// sends nothing. It never fails: telemetry doesn't get to stop a service.
func Start(cfg config.Config, log *slog.Logger) (stop func()) {
	// Every service passes a trace on, whether it records it or not.
	otel.SetTextMapPropagator(propagation.TraceContext{})
	if cfg.TelemetryURL == "" {
		return func() {}
	}
	ctx := context.Background()
	spans, err1 := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(cfg.TelemetryURL+"/v1/traces"))
	points, err2 := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(cfg.TelemetryURL+"/v1/metrics"))
	lines, err3 := otlploghttp.New(ctx, otlploghttp.WithEndpointURL(cfg.TelemetryURL+"/v1/logs"))
	if err := errors.Join(err1, err2, err3); err != nil {
		log.Warn("telemetry: off", "err", err)
		return func() {}
	}
	otel.SetErrorHandler(quiet(log))

	who := identity(cfg.Service, cfg.Instance)
	traces := sdktrace.NewTracerProvider(
		sdktrace.WithResource(who),
		sdktrace.WithBatcher(spans),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.TraceRatio))),
	)
	metrics := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(who),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(points, sdkmetric.WithInterval(Every))),
	)
	logs := sdklog.NewLoggerProvider(
		sdklog.WithResource(who),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(lines)),
	)
	otel.SetTracerProvider(traces)
	otel.SetMeterProvider(metrics)
	otel.SetLoggerProvider(logs)
	// And the Go runtime's own numbers: memory, goroutines, the collector's pauses.
	if err := runtime.Start(); err != nil {
		log.Warn("telemetry: no runtime numbers", "err", err)
	}

	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := errors.Join(traces.Shutdown(ctx), metrics.Shutdown(ctx), logs.Shutdown(ctx))
		if err != nil {
			log.Warn("telemetry: not all of it was sent", "err", err)
		}
	}
}

// identity is who we say we are on every span, point and line: the service,
// its version, and which copy, when there's more than one. No host, no user,
// no path on this disk.
func identity(service, instance string) *resource.Resource {
	who := []attribute.KeyValue{semconv.ServiceName(service), semconv.ServiceVersion(version())}
	if instance != "" {
		who = append(who, semconv.ServiceInstanceID(instance))
	}
	return resource.NewSchemaless(who...)
}

// quiet logs what goes wrong with telemetry at most once a minute. A collector
// that's away would otherwise fill our logs with the news.
func quiet(log *slog.Logger) otel.ErrorHandler {
	var last atomic.Int64
	return otel.ErrorHandlerFunc(func(err error) {
		now := time.Now().Unix()
		if prev := last.Load(); now-prev >= 60 && last.CompareAndSwap(prev, now) {
			log.Warn("telemetry: dropped, the collector can't be reached", "err", err)
		}
	})
}

// Version is the release this program belongs to, stamped in by the build.
// Without it, version falls back to the commit Go stamped in.
var Version string

// version is the release, or the commit the program was built from, as Go stamped it in.
func version() string {
	if Version != "" {
		return Version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision" && len(s.Value) >= 7:
			rev = s.Value[:7]
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "+dirty"
		}
	}
	if rev == "" {
		return "unknown"
	}
	return rev + dirty
}
