package userbotpool

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"golang.org/x/time/rate"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// Direct agent-gate tests (fix-INSPECTOR.md P0-1): delete_messages and
// purge_user against VIP/admin/creator authors delete zero, a request
// with no identity or outside the chat allowlist is a recorded refusal
// deleting nothing, dry-run and unknown immunity refuse, and an audit
// failure before the delete blocks it.

const gateChatID = -100123

type gateFake struct {
	authors    map[int]int64
	immune     map[int64]string // author -> immunity kind
	standing   map[int64]string
	unknown    map[int64]bool
	chatOK     bool
	dry        bool
	dryErr     error
	auditErr   error
	deletedIDs []int
	audits     []pgstore.AuditEntry
}

func (f *gateFake) service() *Service {
	return &Service{
		log: logger.Nop(),
		gate: &agentGateDeps{
			chatAllowed: func(ctx context.Context, chatID int64, requireDelete bool) (bool, error) {
				return f.chatOK && chatID == gateChatID, nil
			},
			dryRun: func(ctx context.Context, chatID int64) (bool, error) {
				return f.dry, f.dryErr
			},
			immunity: func(ctx context.Context, chatID, userID int64) (groupsettings.ImmunityResult, error) {
				if f.unknown[userID] {
					return groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
						errors.New("snapshot degraded")
				}
				if kind, ok := f.immune[userID]; ok {
					return groupsettings.ImmunityResult{State: groupsettings.ImmunityImmune, Reason: kind, Creator: kind == groupsettings.ImmunityReasonCreator}, nil
				}
				return groupsettings.ImmunityResult{State: groupsettings.ImmunityNotImmune, Reason: groupsettings.ImmunityReasonNotImmune}, nil
			},
			standing: func(ctx context.Context, chatID, userID int64) (string, error) {
				if s, ok := f.standing[userID]; ok {
					return s, nil
				}
				return "member", nil
			},
			authors: func(ctx context.Context, chatID int64, ids []int) (map[int]int64, error) {
				out := map[int]int64{}
				for _, id := range ids {
					if a, ok := f.authors[id]; ok {
						out[id] = a
					}
				}
				return out, nil
			},
			deleteMessages: func(ctx context.Context, chatID int64, ids []int) (int, error) {
				f.deletedIDs = append(f.deletedIDs, ids...)
				return len(ids), nil
			},
			searchUserMessages: func(ctx context.Context, chatID, userID int64, limit int) ([]int, error) {
				return []int{11, 12, 13}, nil
			},
			audit: func(ctx context.Context, entry pgstore.AuditEntry) error {
				if f.auditErr != nil {
					return f.auditErr
				}
				f.audits = append(f.audits, entry)
				return nil
			},
		},
	}
}

func purgeIdentity() userbotagent.Identity {
	return userbotagent.Identity{
		Caller: "command-handler/purge", ActorID: 7,
		Reason: "cmd:purge by admin:7", DecisionID: "cmd:-100123:500:purge",
	}
}

func deleteReq(identity userbotagent.Identity, chatID int64, ids []int) userbotagent.Request {
	payload, _ := json.Marshal(map[string]any{"chat_id": chatID, "message_ids": ids})
	return userbotagent.Request{ID: "r1", Op: "delete_messages", Identity: identity, Payload: payload}
}

func respCounts(t *testing.T, resp userbotagent.Response) (deleted, held int) {
	t.Helper()
	if !resp.OK {
		t.Fatalf("response not ok: %s", resp.Error)
	}
	var out struct {
		Deleted  int `json:"deleted"`
		HeldBack int `json:"held_back"`
	}
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		t.Fatal(err)
	}
	return out.Deleted, out.HeldBack
}

func TestAgentGate_DeleteMessagesImmuneAuthorsHeld(t *testing.T) {
	// VIP (42), admin (43), creator known only via live standing (44),
	// ordinary member (45), unknown author (message 5).
	f := &gateFake{
		chatOK:  true,
		authors: map[int]int64{1: 42, 2: 43, 3: 44, 4: 45},
		immune: map[int64]string{
			42: groupsettings.ImmunityReasonVIP,
			43: groupsettings.ImmunityReasonAdmin,
		},
		standing: map[int64]string{44: "creator"},
	}
	s := f.service()
	resp := s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
		deleteReq(purgeIdentity(), gateChatID, []int{1, 2, 3, 4, 5}))
	deleted, held := respCounts(t, resp)
	if deleted != 1 || held != 4 {
		t.Fatalf("deleted=%d held=%d, want 1/4", deleted, held)
	}
	if len(f.deletedIDs) != 1 || f.deletedIDs[0] != 4 {
		t.Fatalf("deleted ids=%v, want only the ordinary member's [4]", f.deletedIDs)
	}
	// Audit before delete (started) and outcome (succeeded), with origin.
	if len(f.audits) != 2 || f.audits[0].Metadata["outcome"] != "started" ||
		f.audits[1].Metadata["outcome"] != "succeeded" ||
		f.audits[0].Metadata["producer"] != "command-handler/purge" ||
		f.audits[0].ActorID != 7 {
		t.Fatalf("audits=%+v", f.audits)
	}
}

func TestAgentGate_NoIdentityAndUnlistedCallerRefusedRecorded(t *testing.T) {
	for name, identity := range map[string]userbotagent.Identity{
		"no identity":      {},
		"unlisted caller":  {Caller: "anyone/on-bus", ActorID: 7, Reason: "x", DecisionID: "d"},
		"missing actor":    {Caller: "command-handler/purge", Reason: "x", DecisionID: "d"},
		"missing decision": {Caller: "command-handler/purge", ActorID: 7, Reason: "x"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &gateFake{chatOK: true, authors: map[int]int64{1: 45}}
			s := f.service()
			resp := s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
				deleteReq(identity, gateChatID, []int{1}))
			if resp.OK {
				t.Fatalf("request without valid identity executed: %+v", resp)
			}
			if len(f.deletedIDs) != 0 {
				t.Fatalf("deleted %v on refused request", f.deletedIDs)
			}
			if len(f.audits) != 1 {
				t.Fatalf("refusal not recorded: audits=%+v", f.audits)
			}
		})
	}
}

func TestAgentGate_ChatOutsideAllowlistRefused(t *testing.T) {
	f := &gateFake{chatOK: true, authors: map[int]int64{1: 45}}
	s := f.service()
	resp := s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
		deleteReq(purgeIdentity(), -100999, []int{1}))
	if resp.OK || len(f.deletedIDs) != 0 {
		t.Fatalf("chat outside allowlist deleted: resp=%+v deleted=%v", resp, f.deletedIDs)
	}
	if len(f.audits) != 1 || f.audits[0].Metadata["outcome"] != "refused_chat_not_allowlisted" {
		t.Fatalf("audits=%+v", f.audits)
	}
}

func TestAgentGate_DryRunAndUnknownRefuse(t *testing.T) {
	f := &gateFake{chatOK: true, dry: true, authors: map[int]int64{1: 45}}
	s := f.service()
	resp := s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
		deleteReq(purgeIdentity(), gateChatID, []int{1}))
	if resp.OK || len(f.deletedIDs) != 0 {
		t.Fatalf("dry-run delete executed: %+v %v", resp, f.deletedIDs)
	}
	if len(f.audits) != 1 || f.audits[0].Metadata["outcome"] != "refused_dry_run" {
		t.Fatalf("audits=%+v", f.audits)
	}

	f = &gateFake{chatOK: true, dryErr: errors.New("mongo down"), authors: map[int]int64{1: 45}}
	s = f.service()
	resp = s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
		deleteReq(purgeIdentity(), gateChatID, []int{1}))
	if resp.OK || len(f.deletedIDs) != 0 {
		t.Fatalf("unknown-snapshot delete executed: %+v %v", resp, f.deletedIDs)
	}

	// Unknown immunity for the only author: held, zero deleted.
	f = &gateFake{chatOK: true, authors: map[int]int64{1: 45}, unknown: map[int64]bool{45: true}}
	s = f.service()
	resp = s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
		deleteReq(purgeIdentity(), gateChatID, []int{1}))
	deleted, held := respCounts(t, resp)
	if deleted != 0 || held != 1 || len(f.deletedIDs) != 0 {
		t.Fatalf("unknown immunity deleted=%d held=%d ids=%v", deleted, held, f.deletedIDs)
	}
}

func TestAgentGate_AuditFailureBlocksDelete(t *testing.T) {
	f := &gateFake{chatOK: true, auditErr: errors.New("pg down"), authors: map[int]int64{1: 45}}
	s := f.service()
	resp := s.gatedDeleteMessages(context.Background(), &Client{selfID: 999},
		deleteReq(purgeIdentity(), gateChatID, []int{1}))
	if resp.OK || len(f.deletedIDs) != 0 {
		t.Fatalf("delete proceeded without audit: %+v %v", resp, f.deletedIDs)
	}
}

func TestAgentGate_PurgeUserImmuneTargetZeroDelete(t *testing.T) {
	for name, kind := range map[string]string{
		"vip":     groupsettings.ImmunityReasonVIP,
		"admin":   groupsettings.ImmunityReasonAdmin,
		"creator": groupsettings.ImmunityReasonCreator,
		"exempt":  groupsettings.ImmunityReasonExempt,
	} {
		t.Run(name, func(t *testing.T) {
			f := &gateFake{chatOK: true, immune: map[int64]string{42: kind}}
			s := f.service()
			payload, _ := json.Marshal(map[string]any{"chat_id": gateChatID, "user_id": 42, "limit": 100})
			resp := s.gatedPurgeUser(context.Background(), &Client{selfID: 999}, userbotagent.Request{
				Op: "purge_user",
				Identity: userbotagent.Identity{
					Caller: "command-handler/delete", ActorID: 7,
					Reason: "cmd:del by admin:7", DecisionID: "cmd:-100123:500:del",
				},
				Payload: payload,
			})
			if resp.OK || len(f.deletedIDs) != 0 {
				t.Fatalf("purge_user against %s executed: %+v %v", name, resp, f.deletedIDs)
			}
			if len(f.audits) != 1 || f.audits[0].Metadata["outcome"] != "refused_immune" {
				t.Fatalf("audits=%+v", f.audits)
			}
		})
	}

	// Ordinary target: deletes, audited before and after.
	f := &gateFake{chatOK: true}
	s := f.service()
	payload, _ := json.Marshal(map[string]any{"chat_id": gateChatID, "user_id": 45, "limit": 100})
	resp := s.gatedPurgeUser(context.Background(), &Client{selfID: 999}, userbotagent.Request{
		Op: "purge_user",
		Identity: userbotagent.Identity{
			Caller: "command-handler/delete", ActorID: 7,
			Reason: "cmd:del by admin:7", DecisionID: "cmd:-100123:500:del",
		},
		Payload: payload,
	})
	deleted, _ := respCounts(t, resp)
	if deleted != 3 || len(f.audits) != 2 {
		t.Fatalf("deleted=%d audits=%+v", deleted, f.audits)
	}
}

// Through the real dispatch table: a delete_messages with no identity
// is refused before any client call, and message_authors requires the
// same identity.
func TestAgentDispatch_GatedOpsRequireIdentity(t *testing.T) {
	for _, op := range []string{"delete_messages", "purge_user", "message_authors"} {
		agentPolicies[op].limiter = rate.NewLimiter(rate.Inf, 100)
	}
	f := &gateFake{chatOK: true, authors: map[int]int64{1: 45}}
	s := f.service()
	resp := s.dispatchAgentOp(context.Background(), &Client{selfID: 999},
		deleteReq(userbotagent.Identity{}, gateChatID, []int{1}))
	if resp.OK || len(f.deletedIDs) != 0 {
		t.Fatalf("dispatch delete without identity executed: %+v %v", resp, f.deletedIDs)
	}
	payload, _ := json.Marshal(map[string]any{"chat_id": gateChatID, "message_ids": []int{1}})
	resp = s.dispatchAgentOp(context.Background(), &Client{selfID: 999}, userbotagent.Request{
		Op: "message_authors", Payload: payload,
	})
	if resp.OK {
		t.Fatalf("message_authors without identity answered: %+v", resp)
	}
	resp = s.dispatchAgentOp(context.Background(), &Client{selfID: 999}, userbotagent.Request{
		Op: "message_authors", Identity: purgeIdentity(), Payload: payload,
	})
	if !resp.OK {
		t.Fatalf("message_authors with identity refused: %s", resp.Error)
	}
}
