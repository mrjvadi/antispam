package bootstrap

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// Healthz is a pure liveness probe (prog.md §30) — if the process can
// answer HTTP at all, it's alive. It intentionally does not check
// downstream dependencies; that's Readyz's job, so a slow Postgres doesn't
// get this process killed and restarted for no reason. Exported so work.go
// (the root binary's own bootstrap path) can mount the same handler instead
// of duplicating it.
func Healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// Readyz checks every downstream dependency this service was wired with
// (prog.md §30) and returns 503 if any is unreachable — a load
// balancer/orchestrator should stop routing traffic here until it recovers,
// but should not necessarily restart the process (that's Healthz's job).
func Readyz(nc *nats.Conn, redis *redisstore.Store, pg *pgstore.Store, mongo *mongostore.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		checks := map[string]bool{}
		ready := true

		natsOK := nc.Status() == nats.CONNECTED
		checks["nats"] = natsOK
		ready = ready && natsOK

		redisOK := redis.Ping(ctx) == nil
		checks["redis"] = redisOK
		ready = ready && redisOK

		pgOK := pg.Ping(ctx) == nil
		checks["postgres"] = pgOK
		ready = ready && pgOK

		mongoOK := mongo.Ping(ctx) == nil
		checks["mongo"] = mongoOK
		ready = ready && mongoOK

		status := http.StatusOK
		if !ready {
			status = http.StatusServiceUnavailable
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"ready": ready, "checks": checks})
	}
}
