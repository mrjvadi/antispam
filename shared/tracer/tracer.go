// Package tracer wraps the OpenTelemetry SDK behind this project's minimal
// Start/Span API (prog.md §30's "OpenTelemetry traces" requirement). Every
// call site across the services was already written against this API when
// it was a no-op stub — InitProvider is the only new call site needed to
// turn it into a real, exported trace.
package tracer

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const tracerName = "antispam"

// Span wraps a real OTel span.
type Span struct {
	otel trace.Span
}

func (s *Span) End() {
	if s.otel != nil {
		s.otel.End()
	}
}

func (s *Span) SetAttr(key string, val any) {
	if s.otel == nil {
		return
	}
	s.otel.SetAttributes(attribute.String(key, fmt.Sprint(val)))
}

func (s *Span) SetError(err error) {
	if s.otel == nil || err == nil {
		return
	}
	s.otel.RecordError(err)
	s.otel.SetStatus(codes.Error, err.Error())
}

// Start creates a new span as a child of ctx's current span, if any — e.g.
// the one FromNATSHeaders attached after extracting an incoming message's
// trace context, so a trace actually spans gateway → dispatcher →
// message-analyzer → action-worker instead of four disconnected traces.
// Before InitProvider is called (or when tracing is disabled), the global
// OTel provider defaults to a no-op, so this stays a safe zero-cost call.
func Start(ctx context.Context, name string) (context.Context, *Span) {
	ctx, sp := otel.Tracer(tracerName).Start(ctx, name)
	return ctx, &Span{otel: sp}
}

// FromNATSHeaders extracts a W3C traceparent/tracestate from NATS message
// headers and attaches it to ctx — call this before Start in every
// consumer so the resulting span continues the producer's trace.
func FromNATSHeaders(ctx context.Context, headers map[string][]string) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(flatten(headers)))
}

// InjectNATSHeaders serializes ctx's current span context into a flat
// string map suitable for NATS message headers — call right before
// publishing so the next hop's FromNATSHeaders can continue this trace.
func InjectNATSHeaders(ctx context.Context) map[string]string {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier
}

// TraceIDFromContext returns the hex-encoded trace ID of ctx's current
// span, or "" if there is none — used to stamp audit log rows (prog.md §23)
// so they can be correlated back to a full request trace.
func TraceIDFromContext(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return sc.TraceID().String()
}

func flatten(headers map[string][]string) map[string]string {
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

// InitProvider sets up the global OTel TracerProvider and propagator. When
// enabled is false or endpoint is empty, tracing stays a no-op (Start still
// works, spans just never leave the process) — keeps local dev/tests free
// of a Jaeger dependency. Returns a shutdown func to flush + close on exit;
// callers must defer it.
func InitProvider(ctx context.Context, serviceName, endpoint string, enabled bool) (shutdown func(context.Context) error, err error) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	noop := func(context.Context) error { return nil }

	if !enabled || endpoint == "" {
		return noop, nil
	}

	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint))
	if err != nil {
		return noop, fmt.Errorf("otlp exporter: %w", err)
	}

	res := resource.NewSchemaless(attribute.String("service.name", serviceName))
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)

	return tp.Shutdown, nil
}
