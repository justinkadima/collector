package index

import "github.com/justinkadima/collector/internal/vault"

// StampsUnder is uncapped, case-sensitive and segment-boundary aware. Work
// must not match Workshop; percent and underscore are literal path bytes.
func (ix *Index) StampsUnder(rel string) (map[string]Stamp, error) {
	query := "SELECT path,hash,modtime,size FROM pages"
	var args []any
	if rel != "" {
		query += " WHERE path=? OR (path>=? AND path<?)"
		args = []any{rel, rel + "/", rel + "0"}
	}
	rows, err := ix.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Stamp{}
	for rows.Next() {
		var path string
		var s Stamp
		if err := rows.Scan(&path, &s.Hash, &s.ModTime, &s.Size); err != nil {
			return nil, err
		}
		out[path] = s
	}
	return out, rows.Err()
}

// ApplyWatchChanges commits the actual changed pages, removals and touches in
// one transaction. Resolving all links once prevents quadratic rebuilds while
// importing an already populated directory.
func (ix *Index) ApplyWatchChanges(upserts []vault.Page, removals []string, touches []vault.Page) error {
	if len(upserts) == 1 && len(removals) == 0 && len(touches) == 0 {
		return ix.Upsert(upserts[0])
	}
	if len(removals) == 1 && len(upserts) == 0 && len(touches) == 0 {
		return ix.Remove(removals[0])
	}
	if len(touches) == 1 && len(upserts) == 0 && len(removals) == 0 {
		p := touches[0]
		return ix.Touch(p.Path, p.Hash, p.ModTime, p.Size)
	}
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, rel := range removals {
		for _, statement := range []string{"DELETE FROM pages WHERE path=?", "DELETE FROM pages_fts WHERE path=?", "DELETE FROM links WHERE src=?", "DELETE FROM events WHERE path=?"} {
			if _, err := tx.Exec(statement, rel); err != nil {
				return err
			}
		}
	}
	for _, p := range upserts {
		if err := upsertTx(tx, p); err != nil {
			return err
		}
	}
	for _, p := range touches {
		if _, err := tx.Exec("UPDATE pages SET hash=?,modtime=?,size=? WHERE path=?", p.Hash, p.ModTime, p.Size, p.Path); err != nil {
			return err
		}
	}
	if len(upserts) > 0 || len(removals) > 0 {
		if err := resolveLinksTx(tx, ""); err != nil {
			return err
		}
	}
	return tx.Commit()
}
