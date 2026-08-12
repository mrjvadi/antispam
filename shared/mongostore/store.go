// Package mongostore is the MongoDB access layer: per-group settings and
// admin permissions (source of truth, see shared/groupsettings for the
// Redis-cached coordinator on top of this), plus an evidence archive for
// flagged content — never clean messages.
package mongostore

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type Store struct {
	db *mongo.Database
}

// New connects to MongoDB with a bounded timeout. Callers should Ping
// immediately after to confirm connectivity, matching the pattern used by
// redisstore/pgstore.
func New(ctx context.Context, uri, dbName string) (*Store, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return nil, fmt.Errorf("mongo connect: %w", err)
	}
	return &Store{db: client.Database(dbName)}, nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.Client().Ping(ctx, nil)
}

func (s *Store) Close(ctx context.Context) error {
	return s.db.Client().Disconnect(ctx)
}
