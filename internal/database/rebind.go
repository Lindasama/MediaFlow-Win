package database

import (
	"context"
	"database/sql"
	"strings"
)

func (s *Store) RebindPublication(ctx context.Context, ch PublicationChange, next Record, entry *Series) error {
	return s.fileTransaction(ctx, ch.Record.ID, RebindFiles, func(tx *sql.Tx) error {
		if err := checkReceipt(ctx, tx, ch); err != nil {
			return err
		}
		if next.ID != ch.Record.ID || len(ch.After) == 0 || ch.After[0].Path != next.Target || ch.After[0].Size != next.Size {
			return ErrOwnership
		}
		if err := detach(ctx, tx, next.ID); err != nil {
			return err
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM file_owners WHERE key=?)", fileKey(next.Target)).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrOwnership
		}
		var tmdb any
		if next.Provider == "tmdb" {
			tmdb = next.MetadataID
		}
		if _, err := tx.ExecContext(ctx, `UPDATE media_records SET title=?,metadata_provider=?,metadata_id=?,tmdb_id=?,season=?,episode=?,target_path=?,error_msg=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=?`, next.Title, next.Provider, next.MetadataID, tmdb, next.Season, next.Episode, next.Target, next.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", artKey(next.ID)); err != nil {
			return err
		}
		if entry != nil && strings.TrimSpace(entry.Name) != "" {
			if err := s.rememberSeries(ctx, tx, *entry); err != nil {
				return err
			}
		}
		return remember(ctx, tx, next.ID, ch.After)
	})
}
