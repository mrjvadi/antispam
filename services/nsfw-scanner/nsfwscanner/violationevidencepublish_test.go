package nsfwscanner

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// violationevidencepublish_test.go covers Lever 2 batching's Bucket C item
// 1 on nsfw-scanner's side: takeAction and handleProfile no longer call
// s.mongo.SaveViolationEvidence directly — both now publish a
// models.ViolationEvidenceRecordedEvent to the SAME subject
// message-analyzer's own consumer reads (see publishViolationEvidence's own
// doc comment). fakeJetStream is the same "embed the interface, override
// only PublishMsgAsync" trick dispatcher's recordgroupmember_test.go and
// message-analyzer's own archiveviolations_test.go already use, duplicated
// here since it's package-private.

type fakeJetStream struct {
	jetstream.JetStream
	mu        sync.Mutex
	published []fakePublishedMsg
}

type fakePublishedMsg struct {
	subject string
	data    []byte
}

func (f *fakeJetStream) PublishMsgAsync(msg *nats.Msg, _ ...jetstream.PublishOpt) (jetstream.PubAckFuture, error) {
	f.mu.Lock()
	f.published = append(f.published, fakePublishedMsg{subject: msg.Subject, data: msg.Data})
	f.mu.Unlock()
	return &fakePubAckFuture{msg: msg}, nil
}

func (f *fakeJetStream) snapshot() []fakePublishedMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakePublishedMsg, len(f.published))
	copy(out, f.published)
	return out
}

type fakePubAckFuture struct{ msg *nats.Msg }

func (f *fakePubAckFuture) Ok() <-chan *jetstream.PubAck {
	ch := make(chan *jetstream.PubAck, 1)
	ch <- &jetstream.PubAck{}
	return ch
}
func (f *fakePubAckFuture) Err() <-chan error { return make(chan error) }
func (f *fakePubAckFuture) Msg() *nats.Msg    { return f.msg }

func findEvidencePublish(t *testing.T, msgs []fakePublishedMsg) models.ViolationEvidenceRecordedEvent {
	t.Helper()
	for _, m := range msgs {
		if m.subject != models.SubjectViolationEvidenceRecorded {
			continue
		}
		var evt models.ViolationEvidenceRecordedEvent
		if err := json.Unmarshal(m.data, &evt); err != nil {
			t.Fatalf("unmarshal evidence payload: %v", err)
		}
		return evt
	}
	t.Fatalf("no message published on subject %q among %d messages", models.SubjectViolationEvidenceRecorded, len(msgs))
	return models.ViolationEvidenceRecordedEvent{}
}

// TestTakeAction_PublishesViolationEvidence covers the real takeAction call
// site (media NSFW detections) end-to-end: it must publish evidence to
// SubjectViolationEvidenceRecorded instead of calling Mongo directly,
// alongside its existing delete/punitive-action publishes.
func TestTakeAction_PublishesViolationEvidence(t *testing.T) {
	js := &fakeJetStream{}
	s := &Scanner{
		pub: publisher.New(js, time.Second, logger.Nop()),
		log: logger.Nop(),
		// mongo left nil on purpose — proves the evidence publish no longer
		// depends on it (see publishViolationEvidence's own doc comment).
	}

	event := models.MediaEvent{ChatID: -200, UserID: 77, MessageID: 12345, MediaType: "photo"}
	resp := &inferenceResponse{NSFW: true, Confidence: 0.93}

	if err := s.takeAction(context.Background(), event, resp, groupsettings.Settings{}); err != nil {
		t.Fatalf("takeAction: %v", err)
	}

	evt := findEvidencePublish(t, js.snapshot())
	if evt.GroupID != event.ChatID || evt.UserID != event.UserID || evt.RefMessageID != event.MessageID {
		t.Errorf("evidence group/user/ref = %d/%d/%d, want %d/%d/%d", evt.GroupID, evt.UserID, evt.RefMessageID, event.ChatID, event.UserID, event.MessageID)
	}
	if evt.ViolationType != string(models.ViolationNSFW) {
		t.Errorf("evidence ViolationType = %q, want %q", evt.ViolationType, models.ViolationNSFW)
	}
	if evt.SourceService != "nsfw-scanner" {
		t.Errorf("evidence SourceService = %q, want %q", evt.SourceService, "nsfw-scanner")
	}
	if evt.Confidence == nil || *evt.Confidence != resp.Confidence {
		t.Errorf("evidence Confidence = %v, want %v", evt.Confidence, resp.Confidence)
	}
}

// TestPublishViolationEvidence_NilPubNoop mirrors
// recordgroupmember_test.go's TestRecordGroupMember_NilPubOrRedisNoops
// assumption: the shared helper both takeAction and handleProfile call must
// not panic when s.pub is nil.
func TestPublishViolationEvidence_NilPubNoop(t *testing.T) {
	s := &Scanner{log: logger.Nop()}
	s.publishViolationEvidence(context.Background(), models.ViolationEvidenceRecordedEvent{UserID: 1})
	// Reaching this line without panicking is the proof.
}

// TestPublishViolationEvidence_PublishesToSharedSubject exercises
// handleProfile's own call shape directly (handleProfile itself needs a
// live HTTP profile-check round trip to reach its publish call, out of
// scope for a unit test) — same helper, same subject, proving nsfw-scanner
// and message-analyzer's archiveViolations genuinely share one subject/
// consumer rather than each getting its own.
func TestPublishViolationEvidence_PublishesToSharedSubject(t *testing.T) {
	js := &fakeJetStream{}
	s := &Scanner{
		pub: publisher.New(js, time.Second, logger.Nop()),
		log: logger.Nop(),
	}

	confidence := 0.88
	s.publishViolationEvidence(context.Background(), models.ViolationEvidenceRecordedEvent{
		Envelope:      models.NewEventEnvelope("nsfw-scanner", 0, 0),
		UserID:        99,
		ViolationType: string(models.ViolationProfanity),
		Detail:        "scam profile",
		Confidence:    &confidence,
		SourceService: "nsfw-scanner",
	})

	evt := findEvidencePublish(t, js.snapshot())
	if evt.UserID != 99 || evt.SourceService != "nsfw-scanner" {
		t.Errorf("evidence = %+v, unexpected", evt)
	}
}
