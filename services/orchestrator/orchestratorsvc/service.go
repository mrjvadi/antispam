// Package orchestratorsvc is services/orchestrator's whole job (2026-08-30
// explicit user request: "وقتی درخواست ثبت یه سشن میدیم یه uuid بهمون
// بده و وقتی زدیم ران، اون uuid بره یه userbot رو با داکر بالا بیاره" —
// registering a new session request hands back a UUID, and running that
// UUID brings up a userbot via Docker). It listens for "launch a new
// userbot-login container" requests and does exactly that via the Docker
// Engine API — nothing else.
//
// Why its own isolated service rather than a capability added to
// command-handler (which already parses /userbotlogin): actually
// launching a sibling container needs the Docker socket mounted in, and
// that access is effectively root-equivalent on the host — anything that
// can talk to dockerd can run arbitrary containers with arbitrary mounts.
// command-handler processes admin-typed text from Telegram; giving that
// same process host-root access multiplies the blast radius of any bug or
// compromise there. This service does nothing else — it can't run
// arbitrary commands, only the one narrow "start a userbot-login
// container for this slot" action — so a socket mount here is a much
// smaller, auditable surface.
package orchestratorsvc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/go-faster/errors"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// inboxSlot is this service's own fixed userbotagent inbox — reused as-is
// from shared/userbotagent's existing KV request/reply relay (built for
// per-account command dispatch in services/userbot-pool) rather than
// standing up a fourth near-identical relay package. A single-flight
// inbox is an accepted simplification here, same as shared/userbotlogin's
// own login relay: launching a new userbot login is a rare, deliberate
// admin action, not something that needs real concurrency.
const inboxSlot = "orchestrator"

// launchOp launches a login-only container for a slot (see
// services/userbot-login) — it authorizes and saves a session, nothing
// else. launchPoolOp launches the real, long-lived userbot-pool agent for
// an already-authorized slot — added 2026-08-31, closing a real gap found
// live: services/userbot-login's own doc comment already assumed
// "services/userbot-pool's own Service (same account slot) picks up the
// now-authorized session... on its own next start", but nothing had ever
// actually started that next process — a slot could finish login and then
// simply sit there, authorized but never actually running, answering
// nothing. loginsvc now calls this itself the moment its own login
// succeeds (see services/userbot-login/loginsvc/service.go).
const (
	launchOp     = "launch_userbot_login"
	launchPoolOp = "launch_userbot_pool"
)

// dockerNetworkEnv/dockerImageEnv name the two facts about the deployment
// this service otherwise has no way to know — which docker-compose
// network the fleet's containers share (so the new container can reach
// nats/postgres/etc by hostname) and which image to launch. Both default
// to this project's actual current values (docker compose's default
// network name is "<project dir basename>_default", and /opt/antispam's
// basename is "antispam"), overridable if either ever changes.
const (
	dockerNetworkEnv     = "ORCHESTRATOR_NETWORK"
	defaultDockerNetwork = "antispam_default"
	dockerImageEnv       = "ORCHESTRATOR_IMAGE"
	defaultDockerImage   = "tg-moderation:dev"
)

type Service struct {
	js     jetstream.JetStream
	log    *logger.Logger
	docker *client.Client
}

func NewService(js jetstream.JetStream, log *logger.Logger) (*Service, error) {
	docker, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, errors.Wrap(err, "docker client")
	}
	return &Service{js: js, log: log, docker: docker}, nil
}

func (s *Service) Name() string { return "orchestrator" }

// Start loops handling launch requests forever. Requires
// /var/run/docker.sock mounted into this container and nothing else — see
// this package's own doc comment for why that access lives here and
// nowhere else in the fleet.
func (s *Service) Start(ctx context.Context) error {
	// One persistent watcher across this whole loop, not a fresh one per
	// request — see shared/userbotagent.ListenForCalls' own doc comment
	// for the real, reproduced bug this fixes (found live 2026-08-31 via
	// cmdhandler/purge.go's own occasional unexplained delegation
	// timeouts, the same underlying loop shape this service also used).
	watcher, err := userbotagent.ListenForCalls(ctx, s.js, inboxSlot)
	if err != nil {
		return errors.Wrap(err, "start listening")
	}
	defer watcher.Stop()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		req, err := userbotagent.ReceiveCall(ctx, s.js, inboxSlot, watcher)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Warn("orchestrator: receive call failed — re-establishing the watch", logger.Error(err))
			watcher.Stop()
			watcher, err = userbotagent.ListenForCalls(ctx, s.js, inboxSlot)
			if err != nil {
				return errors.Wrap(err, "re-establish listening")
			}
			continue
		}
		resp := s.dispatch(ctx, req)
		if err := userbotagent.Reply(ctx, s.js, inboxSlot, req, resp); err != nil {
			s.log.Warn("orchestrator: reply failed", logger.Error(err))
		}
	}
}

// dispatch is the sole gate between shared/userbotagent's NATS relay and
// this service's Docker socket — every request passes through policy.go's
// three checks, in order, before its own case below ever runs: (1) does
// this op have a policy entry at all — an unrecognized op is rejected
// outright; (2) does the payload pass that op's validator — a malformed
// slot never reaches the Docker Engine API; (3) has that op's rate
// limiter got budget left right now. Every outcome is logged here, in one
// place, as this service's whole audit trail.
func (s *Service) dispatch(ctx context.Context, req userbotagent.Request) userbotagent.Response {
	policy, known := opPolicyFor(req.Op)
	if !known {
		s.log.Warn("orchestrator: rejected — unknown op", logger.String("op", req.Op))
		return errResponse(fmt.Sprintf("op %q is not allowed by policy", req.Op))
	}
	if err := policy.validate(req.Payload); err != nil {
		s.log.Warn("orchestrator: rejected — payload failed policy validation",
			logger.String("op", req.Op), logger.Error(err))
		return errResponse(fmt.Sprintf("payload rejected by policy: %s", err.Error()))
	}
	if !policy.limiter.Allow() {
		s.log.Warn("orchestrator: rejected — rate limit exceeded", logger.String("op", req.Op))
		return errResponse(fmt.Sprintf("op %q is rate-limited — try again shortly", req.Op))
	}

	switch req.Op {
	case launchOp, launchPoolOp:
		var p struct {
			Slot string `json:"slot"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || strings.TrimSpace(p.Slot) == "" {
			return errResponse(`invalid payload: need {"slot": "..."}`)
		}
		s.log.Info("orchestrator: handling op", logger.String("op", req.Op), logger.String("slot", p.Slot))
		targetService := "userbot-login"
		if req.Op == launchPoolOp {
			targetService = "userbot-pool"
		}
		containerID, err := s.launchContainer(ctx, p.Slot, targetService)
		if err != nil {
			return errResponse(err.Error())
		}
		data, _ := json.Marshal(map[string]any{"container_id": containerID})
		return userbotagent.Response{OK: true, Payload: data}
	default:
		return errResponse(fmt.Sprintf("unknown op %q", req.Op))
	}
}

func errResponse(msg string) userbotagent.Response {
	return userbotagent.Response{OK: false, Error: msg}
}

// launchContainer starts a fresh container for slot running targetService
// ("userbot-login" or "userbot-pool") — the same image and environment
// every other fleet container runs with (this process inherits the
// identical env_file, so forwarding its own os.Environ() carries
// NATS_URL/POSTGRES_*/USERBOT_*/SUPER_ADMIN_IDS/BOT_TOKENS/etc. through
// unchanged), overriding only SERVICE and USERBOT_ACCOUNT_ID. One
// implementation shared by both launchOp and launchPoolOp — the two only
// ever differed in which binary mode they start.
func (s *Service) launchContainer(ctx context.Context, slot, targetService string) (string, error) {
	image := envOr(dockerImageEnv, defaultDockerImage)
	networkName := envOr(dockerNetworkEnv, defaultDockerNetwork)

	env := forwardedEnv(slot, targetService)
	containerName := "antispam-" + targetService + "-" + sanitizeSlot(slot)

	resp, err := s.docker.ContainerCreate(ctx,
		&container.Config{Image: image, Env: env},
		&container.HostConfig{
			NetworkMode:   container.NetworkMode(networkName),
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		},
		&network.NetworkingConfig{},
		nil,
		containerName,
	)
	if err != nil {
		// A name conflict here means a container for this exact slot was
		// already created — almost always by an earlier, successful
		// dispatch of this very same request. Found live (2026-08-31): a
		// NATS reconnect blip (this project has had several — search logs
		// for "nats disconnected") can redeliver the same already-deleted
		// "req.orchestrator" KV entry to WaitForCall's watcher a second
		// time, so this whole launch runs twice for one real user action.
		// The first run already created and started the container fine;
		// this second run must not report failure back to the caller
		// (which is exactly what a user watching an error message with no
		// actual problem behind it looks like) — it should recognize its
		// own already-done work and return the existing container's id,
		// the same idempotent-success shape Client.JoinOrResolve already
		// uses for USER_ALREADY_PARTICIPANT.
		if errdefs.IsConflict(err) {
			if existing, inspectErr := s.docker.ContainerInspect(ctx, containerName); inspectErr == nil {
				s.log.Info("orchestrator: launch was a duplicate dispatch — reusing the already-running container",
					logger.String("slot", slot), logger.String("service", targetService),
					logger.String("container_id", existing.ID), logger.String("container_name", containerName))
				return existing.ID, nil
			}
		}
		return "", errors.Wrap(err, "create container")
	}
	if err := s.docker.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		return "", errors.Wrap(err, "start container")
	}
	s.log.Info("orchestrator: launched container",
		logger.String("slot", slot), logger.String("service", targetService),
		logger.String("container_id", resp.ID), logger.String("container_name", containerName))
	return resp.ID, nil
}

// forwardedEnv copies this process's own environment (identical env_file
// to every other fleet container) and overrides just the two vars that
// pick out this specific run: which binary mode to start, and which
// account slot it's for.
func forwardedEnv(slot, targetService string) []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+2)
	for _, kv := range base {
		if strings.HasPrefix(kv, "SERVICE=") || strings.HasPrefix(kv, "USERBOT_ACCOUNT_ID=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "SERVICE="+targetService, "USERBOT_ACCOUNT_ID="+slot)
}

// sanitizeSlot keeps a container name valid ([a-zA-Z0-9][a-zA-Z0-9_.-]+)
// even if a future caller ever passes something other than a UUID as
// slot — UUIDs themselves already satisfy this; this is defense in depth.
func sanitizeSlot(slot string) string {
	var b strings.Builder
	for _, r := range slot {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return b.String()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
