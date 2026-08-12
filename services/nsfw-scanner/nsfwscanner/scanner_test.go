package nsfwscanner

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInferenceRequestNeverContainsBotToken(t *testing.T) {
	payload, err := json.Marshal(inferenceRequest{FileID: "file-1", MediaType: "photo"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "bot_token") {
		t.Fatalf("inference payload leaked credential field: %s", payload)
	}
}
