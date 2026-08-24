package dispatcher

import (
	"encoding/json"
	"testing"
)

func TestReplyMediaIdentityUsesStableUniqueIDForSupportedMedia(t *testing.T) {
	tests := []struct {
		name string
		set  func(*rawReplyMessage)
		want string
	}{
		{"photo", func(m *rawReplyMessage) {
			m.Photo = []json.RawMessage{json.RawMessage(`{"file_id":"small","file_unique_id":"small-u"}`), json.RawMessage(`{"file_id":"large","file_unique_id":"photo-u"}`)}
		}, "photo-u"},
		{"video", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"video-u"}`)
			m.Video = &raw
		}, "video-u"},
		{"gif", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"gif-u"}`)
			m.Animation = &raw
		}, "gif-u"},
		{"sticker", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"sticker-u"}`)
			m.Sticker = &raw
		}, "sticker-u"},
		{"document", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"document-u"}`)
			m.Document = &raw
		}, "document-u"},
		{"voice", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"voice-u"}`)
			m.Voice = &raw
		}, "voice-u"},
		{"audio", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"audio-u"}`)
			m.Audio = &raw
		}, "audio-u"},
		{"video_note", func(m *rawReplyMessage) {
			raw := json.RawMessage(`{"file_id":"temporary","file_unique_id":"note-u"}`)
			m.VideoNote = &raw
		}, "note-u"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			message := &rawReplyMessage{}
			tt.set(message)
			mediaType, uniqueID := replyMediaIdentity(message)
			if mediaType != tt.name || uniqueID != tt.want {
				t.Fatalf("replyMediaIdentity = (%q, %q), want (%q, %q)", mediaType, uniqueID, tt.name, tt.want)
			}
		})
	}
}

func TestReplyMediaIdentityDoesNotFallBackToTemporaryFileID(t *testing.T) {
	raw := json.RawMessage(`{"file_id":"temporary-only"}`)
	mediaType, uniqueID := replyMediaIdentity(&rawReplyMessage{Video: &raw})
	if mediaType != "video" || uniqueID != "" {
		t.Fatalf("got (%q, %q), want video with no stable identity", mediaType, uniqueID)
	}
}
