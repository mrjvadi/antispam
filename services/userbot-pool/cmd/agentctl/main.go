// agentctl is a standalone CLI, deliberately outside bootstrap.Run (it
// needs only NATS, not the full service Infra) that issues one op against
// a running services/userbot-pool account via shared/userbotagent and
// prints the JSON response. Built into the same image as /worker so it can
// be run with `docker exec <container> /agentctl <slot> <op> [json payload]`
// — this is the "test section" requested 2026-08-30: a way to send
// commands into a real test group through the userbot account and read
// back what happened, without needing a terminal login or a one-off
// script each time.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: agentctl <slot> <op> [json-payload]")
		fmt.Fprintln(os.Stderr, "  ops: ping | join_invite {\"invite\":\"...\"} | send_message {\"chat_id\":-100...,\"text\":\"...\"} | read_recent {\"chat_id\":-100...,\"limit\":20}")
		os.Exit(2)
	}
	slot, op := os.Args[1], os.Args[2]
	payload := json.RawMessage("{}")
	if len(os.Args) > 3 {
		payload = json.RawMessage(os.Args[3])
	}

	log := logger.New(os.Getenv("LOG_LEVEL"))
	natsURL := config.Env("NATS_URL", "nats://localhost:4222")

	nc, err := natsclient.Connect(natsURL, "agentctl", log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect nats:", err)
		os.Exit(1)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "jetstream:", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Punitive ops (delete_messages, purge_user) and message_authors are
	// gated on an explicit caller identity (agentgate.go): the operator
	// must name an allowlisted caller, actor, reason and decision id via
	// env, or the agent refuses and records it. Non-punitive ops ignore
	// the identity.
	actorID, _ := strconv.ParseInt(os.Getenv("AGENTCTL_ACTOR_ID"), 10, 64)
	identity := userbotagent.Identity{
		Caller:     os.Getenv("AGENTCTL_CALLER"),
		ActorID:    actorID,
		Reason:     os.Getenv("AGENTCTL_REASON"),
		DecisionID: os.Getenv("AGENTCTL_DECISION_ID"),
	}
	respPayload, err := userbotagent.CallAs(ctx, js, slot, op, payload, identity, 45*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	var pretty any
	if err := json.Unmarshal(respPayload, &pretty); err == nil {
		out, _ := json.MarshalIndent(pretty, "", "  ")
		fmt.Println(string(out))
	} else {
		fmt.Println(string(respPayload))
	}
}
