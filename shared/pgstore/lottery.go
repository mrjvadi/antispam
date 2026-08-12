package pgstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"math/big"
	"time"
)

// Lottery mirrors lotteries (plan 008 §14.2).
type Lottery struct {
	ID          int64
	GroupID     int64
	CreatedBy   int64
	PrizeText   string
	WinnerCount int
	Status      string // open | drawn | cancelled
	Seed        int64
	MessageID   int64
	EndsAt      *time.Time
	CreatedAt   time.Time
	DrawnAt     *time.Time
}

// CreateLottery inserts a new open lottery and returns its id. seed is
// generated here via crypto/rand — unpredictable at creation time, but
// recorded on the row so the eventual draw is reproducible/auditable
// (plan 008 §14.2: "deterministic/auditable draw seed یا روش شفاف").
func (s *Store) CreateLottery(ctx context.Context, groupID, createdBy int64, prizeText string, winnerCount int, endsAt *time.Time) (int64, error) {
	if err := s.UpsertGroup(ctx, groupID, "", ""); err != nil {
		return 0, err
	}
	if createdBy != 0 {
		if err := s.UpsertUser(ctx, createdBy, "", "", "", false); err != nil {
			return 0, err
		}
	}
	seedBig, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO lotteries (group_id, created_by, prize_text, winner_count, status, seed, ends_at)
		VALUES ($1, $2, $3, $4, 'open', $5, $6)
		RETURNING id
	`, groupID, nullInt64(createdBy), prizeText, winnerCount, seedBig.Int64(), endsAt).Scan(&id)
	return id, err
}

// SetLotteryMessageID records the join-prompt message id after it's sent
// — needed so a later draw/cancel can edit or reference the same message.
func (s *Store) SetLotteryMessageID(ctx context.Context, id, messageID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE lotteries SET message_id = $2 WHERE id = $1`, id, messageID)
	return err
}

func (s *Store) GetLottery(ctx context.Context, id int64) (*Lottery, error) {
	var l Lottery
	var createdBy, messageID *int64
	var endsAt, drawnAt *time.Time
	err := s.db.QueryRowContext(ctx, `
		SELECT id, group_id, created_by, prize_text, winner_count, status, seed, message_id, ends_at, created_at, drawn_at
		FROM lotteries WHERE id = $1
	`, id).Scan(&l.ID, &l.GroupID, &createdBy, &l.PrizeText, &l.WinnerCount, &l.Status, &l.Seed, &messageID, &endsAt, &l.CreatedAt, &drawnAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if createdBy != nil {
		l.CreatedBy = *createdBy
	}
	if messageID != nil {
		l.MessageID = *messageID
	}
	l.EndsAt = endsAt
	l.DrawnAt = drawnAt
	return &l, nil
}

// JoinLottery records one entry — the (lottery_id, user_id) primary key
// is the duplicate-join guard; joined=false means the user had already
// entered, not an error.
func (s *Store) JoinLottery(ctx context.Context, lotteryID, userID int64) (joined bool, err error) {
	if err := s.UpsertUser(ctx, userID, "", "", "", false); err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO lottery_entries (lottery_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
	`, lotteryID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) CountLotteryEntries(ctx context.Context, lotteryID int64) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM lottery_entries WHERE lottery_id = $1`, lotteryID).Scan(&n)
	return n, err
}

func (s *Store) ListLotteryEntries(ctx context.Context, lotteryID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM lottery_entries WHERE lottery_id = $1 ORDER BY joined_at`, lotteryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetLotteryStatus backs /cancellottery and the pre-draw status check —
// idempotent (setting an already-set status is a harmless no-op update).
func (s *Store) SetLotteryStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE lotteries SET status = $2 WHERE id = $1`, id, status)
	return err
}

// RecordLotteryWinners marks the lottery drawn and stores the winner list
// transactionally — a partial write (status drawn but no winners, or vice
// versa) would make the result unauditable.
func (s *Store) RecordLotteryWinners(ctx context.Context, lotteryID int64, winnerIDs []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `UPDATE lotteries SET status = 'drawn', drawn_at = now() WHERE id = $1`, lotteryID); err != nil {
		return err
	}
	for _, uid := range winnerIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO lottery_winners (lottery_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING
		`, lotteryID, uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}
