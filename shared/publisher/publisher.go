package publisher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

var (
	publishTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nats_publish_total",
		Help: "Messages published to NATS JetStream",
	}, []string{"subject", "status"})
)

type Publisher struct {
	js      jetstream.JetStream
	timeout time.Duration
	log     *logger.Logger
}

func New(js jetstream.JetStream, timeout time.Duration, log *logger.Logger) *Publisher {
	return &Publisher{js: js, timeout: timeout, log: log}
}

// traceHeaders builds NATS message headers carrying ctx's current span
// context (prog.md §30/§4 — every event should be traceable through the
// complete pipeline), so the consuming service's FromNATSHeaders can
// continue this trace instead of starting a disconnected new one.
func traceHeaders(ctx context.Context) nats.Header {
	h := nats.Header{}
	for k, v := range tracer.InjectNATSHeaders(ctx) {
		h.Set(k, v)
	}
	return h
}

// Publish marshals v to JSON and publishes to subject with async ack.
func (p *Publisher) Publish(ctx context.Context, subject string, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	if err := preflight(subject, len(payload)); err != nil {
		publishTotal.WithLabelValues(subject, "rejected").Inc()
		return err
	}

	pubCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	msg := &nats.Msg{Subject: subject, Data: payload, Header: traceHeaders(ctx)}
	ack, err := p.js.PublishMsgAsync(msg)
	if err != nil {
		publishTotal.WithLabelValues(subject, "error").Inc()
		return fmt.Errorf("PublishAsync %s: %w", subject, err)
	}

	select {
	case <-ack.Ok():
		publishTotal.WithLabelValues(subject, "ok").Inc()
		return nil
	case e := <-ack.Err():
		publishTotal.WithLabelValues(subject, "nack").Inc()
		return fmt.Errorf("jetstream nack on %s: %w", subject, e)
	case <-pubCtx.Done():
		publishTotal.WithLabelValues(subject, "timeout").Inc()
		p.log.Warn("publish timeout", logger.String("subject", subject))
		return fmt.Errorf("publish timeout on %s", subject)
	}
}

// preflight rejects a publish before it ever reaches the NATS client —
// plan 012 §12 Phase B item 6 ("publisher subject/size preflight"). An
// empty subject would otherwise fail deep inside the NATS client with a
// less obvious error; an oversized payload would otherwise fail only after
// PublishMsgAsync has already done its work, when this check costs nothing.
func preflight(subject string, payloadLen int) error {
	if subject == "" {
		return fmt.Errorf("publish: empty subject")
	}
	if payloadLen > natsclient.MaxMsgSize {
		return fmt.Errorf("publish %s: payload %d bytes exceeds MaxMsgSize %d", subject, payloadLen, natsclient.MaxMsgSize)
	}
	return nil
}

// PublishRaw publishes raw bytes (gateway uses this — no JSON marshaling).
func (p *Publisher) PublishRaw(ctx context.Context, subject string, payload []byte) error {
	if err := preflight(subject, len(payload)); err != nil {
		publishTotal.WithLabelValues(subject, "too_large").Inc()
		return err
	}

	pubCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	msg := &nats.Msg{Subject: subject, Data: payload, Header: traceHeaders(ctx)}
	ack, err := p.js.PublishMsgAsync(msg)
	if err != nil {
		publishTotal.WithLabelValues(subject, "error").Inc()
		return fmt.Errorf("PublishAsync raw %s: %w", subject, err)
	}

	select {
	case <-ack.Ok():
		publishTotal.WithLabelValues(subject, "ok").Inc()
		return nil
	case e := <-ack.Err():
		publishTotal.WithLabelValues(subject, "nack").Inc()
		return fmt.Errorf("nack on %s: %w", subject, e)
	case <-pubCtx.Done():
		publishTotal.WithLabelValues(subject, "timeout").Inc()
		return fmt.Errorf("timeout on %s", subject)
	}
}
