package sqlite

import (
	"context"
	"database/sql"
)

func (s *Store) DailyBriefOwner(ctx context.Context) (string, int64, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	privacy, err := readCapabilityPrivacy(ctx, tx)
	return privacy.owner, privacy.epoch, err
}
