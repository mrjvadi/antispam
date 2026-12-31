package models

import (
	"encoding/json"
	"testing"
)

// origin_test.go covers the fix-COURT.md package 1 origin contract:
// Producer/DecisionID/AuthorID on ActionRequest and the punitive
// classification action-worker's final gate relies on.

func TestActionRequestOriginFieldsRoundTrip(t *testing.T) {
	req := ActionRequest{
		GroupID: -1001, UserID: 42, AuthorID: 43, MessageID: 7,
		Action: ActionDelete, Reason: "synthetic",
		Producer: "message-analyzer/rule", DecisionID: "dec-1", ActorID: 99,
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(b, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["producer"] != "message-analyzer/rule" || wire["decision_id"] != "dec-1" || wire["author_id"] != float64(43) {
		t.Errorf("wire origin fields wrong: %v", wire)
	}
	var back ActionRequest
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Producer != req.Producer || back.DecisionID != req.DecisionID || back.AuthorID != req.AuthorID {
		t.Errorf("round trip lost origin: %+v", back)
	}
}

func TestIsPunitiveAndTarget(t *testing.T) {
	cases := []struct {
		name     string
		req      ActionRequest
		punitive bool
		target   int64
	}{
		{"manual ban", ActionRequest{Action: ActionBan, UserID: 42, ActorID: 99, Producer: "command-handler/manual"}, true, 42},
		{"mute", ActionRequest{Action: ActionMute, UserID: 42}, true, 42},
		{"kick", ActionRequest{Action: ActionKick, UserID: 42}, true, 42},
		{"warn", ActionRequest{Action: ActionWarn, UserID: 42}, true, 42},
		{"decline", ActionRequest{Action: ActionDeclineJoinRequest, UserID: 42}, true, 42},
		{"global ban", ActionRequest{Action: ActionGlobalBan, UserID: 42}, true, 42},
		{"delete targets author", ActionRequest{Action: ActionDelete, UserID: 42, AuthorID: 43}, true, 43},
		{"delete falls back to user", ActionRequest{Action: ActionDelete, UserID: 42}, true, 42},
		{"purge targets author", ActionRequest{Action: ActionPurge, AuthorID: 43}, true, 43},
		{"named command cleanup delete", ActionRequest{Action: ActionDelete, AuthorID: 43, Producer: ProducerServiceCommandCleanup}, false, 43},
		{"named panel cleanup delete", ActionRequest{Action: ActionDelete, Producer: ProducerServicePanelCleanup}, false, 0},
		{"named join-gate cleanup delete", ActionRequest{Action: ActionDelete, AuthorID: 43, Producer: ProducerJoinGateCleanup}, false, 43},
		{"substring cleanup claim is punitive", ActionRequest{Action: ActionDelete, AuthorID: 43, Producer: "evil-cleanup"}, true, 43},
		{"substring panel claim is punitive", ActionRequest{Action: ActionDelete, AuthorID: 43, Producer: "x-panel-y"}, true, 43},
		{"service prefix claim is punitive", ActionRequest{Action: ActionDelete, AuthorID: 43, Producer: "service:whatever"}, true, 43},
		{"legacy reason label is punitive", ActionRequest{Action: ActionDelete, AuthorID: 43, Reason: "command message cleanup"}, true, 43},
		{"purge with service producer is punitive", ActionRequest{Action: ActionPurge, AuthorID: 43, Producer: ProducerServiceCommandCleanup}, true, 43},
		{"manual delete is punitive", ActionRequest{Action: ActionDelete, AuthorID: 43, Producer: "command-handler/delete", ActorID: 99}, true, 43},
		{"demote is the lawful first step", ActionRequest{Action: ActionDemote, UserID: 42}, false, 42},
		{"unban", ActionRequest{Action: ActionUnban, UserID: 42}, false, 42},
		{"send", ActionRequest{Action: ActionSendMessage, UserID: 42}, false, 42},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.req.IsPunitive(); got != tc.punitive {
				t.Errorf("IsPunitive=%v want %v", got, tc.punitive)
			}
			if got := tc.req.PunitiveTargetID(); got != tc.target {
				t.Errorf("PunitiveTargetID=%d want %d", got, tc.target)
			}
		})
	}
}
