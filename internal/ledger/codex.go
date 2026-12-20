package ledger

import (
	"database/sql"

	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/event"
)

// ReconcileCodex accepts only an exact replay of the previous payload. Changes
// are atomic with their revisions and permit. A reverted or conflicting fact
// remains authoritative. Cached readers only overlay committed revisions.
func (l *Ledger) ReconcileCodex(events []event.UsageEvent, apply bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	edited := map[string]bool{}
	reverted := map[string]bool{}
	rows, err := tx.Query("SELECT fact_id,reason FROM revisions WHERE fact_id LIKE 'codex' || char(31) || '%' ORDER BY id")
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, reason string
		if err := rows.Scan(&id, &reason); err != nil {
			rows.Close()
			return err
		}
		edited[id] = true
		reverted[id] = reason != "codex-inclusive-output" && reason != "codex-inherited-prefix" && reason != mixedReason
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// The baseline and retained calls are also part of the proof. Compare
	// them before allowing a closing counter to withdraw an old fact.
	witness := map[int]bool{}
	for i, e := range events {
		if p := e.Codex; e.Source == "codex" && p != nil && p.Mixed > 0 && p.Mixed < i {
			for j := i - p.Mixed - 1; j < i; j++ {
				witness[j] = true
			}
		}
	}
	for i, e := range events {
		if e.Source != "codex" {
			continue
		}
		id, ok := Key(e)
		if !ok {
			continue
		}
		p := e.Codex
		mixed := p != nil && p.Mixed > 0
		oldCache := !apply && (p == nil || p.Format < event.CodexFormat)
		candidate := apply && !mixed && p != nil && p.Inclusive && (p.Delta.ReasoningOutputTokens > 0 || e.Output != p.Delta.OutputTokens || e.Miss+e.CacheRead != p.Delta.InputTokens)
		if !edited[id] && !candidate && !mixed && !oldCache && !witness[i] {
			continue
		}
		cur, ver, found, err := loadFact(tx, id)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if mixed && !reverted[id] && cur.Hash != factFrom(e, id).Hash {
			if apply {
				changed, err := correctMixed(tx, cur, ver, events, i)
				if err != nil {
					return err
				}
				if changed {
					edited[id] = true
					continue
				}
			}
			// Neither an uncommitted hot-cache correction nor a conflicting
			// historical payload can replace a durable fact.
			copyProof := *p
			copyProof.Unresolved = true
			events[i].Codex = &copyProof
		}
		if candidate && !reverted[id] && (!edited[id] || ver == 2) {
			changed, err := correctCodex(tx, cur, ver, e)
			if err != nil {
				return err
			}
			if changed {
				edited[id] = true
				continue
			}
		}
		if witness[i] && !reverted[id] && p != nil && cur.Hash != factFrom(e, id).Hash {
			copyProof := *p
			copyProof.Unresolved = true
			events[i].Codex = &copyProof
		}
		if mixed || witness[i] || ver == event.CodexFormat || edited[id] && cur.TS == e.Timestamp.UnixNano() && cur.Model == e.Model && cur.Vendor == e.Vendor {
			events[i].Derivation = cur.Derivation
			events[i].SkipRequest = cur.Skip || cur.Derivation == event.CodexReplay
			if mixed || witness[i] {
				events[i].Timestamp = cur.event().Timestamp
				events[i].Model, events[i].Vendor, events[i].Quality = cur.Model, cur.Vendor, event.Quality(cur.Quality)
			}
			events[i].Miss, events[i].CacheRead, events[i].CacheCreate = cur.Miss, cur.CacheRead, cur.CacheCreate
			events[i].Output, events[i].Reasoning = cur.Output, cur.Reasoning
		}
	}
	if apply {
		if err := recordCodexEvidence(tx, events); err != nil {
			return err
		}
		if err := recordMixedPending(tx, events, true); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func correctCodex(tx *sql.Tx, cur fact, ver int, e event.UsageEvent) (bool, error) {
	p := e.Codex
	d := p.Delta
	prev := e
	prev.Miss, prev.CacheRead, prev.CacheCreate = d.InputTokens-d.CachedInputTokens, d.CachedInputTokens, d.CacheWriteInputTokens
	prev.Output, prev.Reasoning = d.OutputTokens, d.ReasoningOutputTokens
	if ver == 1 {
		prev.Output += prev.Reasoning
	}
	nextVer, reason := 2, "codex-inclusive-output"
	if e.Miss != prev.Miss || e.CacheRead != prev.CacheRead || e.Output != d.OutputTokens || e.Reasoning != prev.Reasoning {
		last := p.Last
		if !p.Inherited || !p.First || cur.RequestKey != "1" || e.Miss != last.InputTokens-last.CachedInputTokens || e.CacheRead != last.CachedInputTokens || e.Output != last.OutputTokens || e.Reasoning != last.ReasoningOutputTokens {
			return false, nil
		}
		nextVer, reason = 3, "codex-inherited-prefix"
	}
	if ver >= nextVer || cur.Hash != factFrom(prev, cur.ID).Hash || cur.Hash != hashFact(cur) {
		return false, nil
	}
	next := factFrom(e, cur.ID)
	if !superset(cur, next) || next.Miss < 0 || next.Output < 0 || next.CacheRead < 0 || next.Reasoning < 0 || next.CacheCreate != cur.CacheCreate {
		return false, nil
	}
	if err := insertRevision(tx, cur, next, ver, nextVer, reason); err != nil {
		return false, err
	}
	if err := writeFact(tx, next, nextVer); err != nil {
		return false, err
	}
	return true, adjustPermit(tx, reason, factTokens(next)-factTokens(cur))
}

const mixedReason = "codex-mixed-overlap"

func correctMixed(tx *sql.Tx, cur fact, ver int, rows []event.UsageEvent, i int) (bool, error) {
	before, after, ok := codex.MixedAmounts(rows, i)
	if !ok || ver < 1 || ver > 2 || cur.Hash != hashFact(cur) {
		return false, nil
	}
	if ver == 1 && before.Codex.Inclusive {
		before.Output += before.Reasoning
	}
	next := factFrom(after, cur.ID)
	if cur.Hash != factFrom(before, cur.ID).Hash || next.Hash != factFrom(rows[i], cur.ID).Hash || !superset(cur, next) {
		return false, nil
	}
	// A matching delta alone is insufficient. Every retained call must
	// already be durable and distinct before we retire the duplicate.
	seen := map[string]bool{cur.ID: true}
	for _, part := range rows[i-after.Codex.Mixed-1 : i] {
		id, ok := Key(part)
		if !ok || seen[id] {
			return false, nil
		}
		seen[id] = true
		f, _, found, err := loadFact(tx, id)
		if err != nil {
			return false, err
		}
		if !found || f.Hash != hashFact(f) || f.Hash != factFrom(part, id).Hash {
			return false, nil
		}
	}
	if err := insertRevision(tx, cur, next, ver, event.CodexFormat, mixedReason); err != nil {
		return false, err
	}
	if err := writeFact(tx, next, event.CodexFormat); err != nil {
		return false, err
	}
	return true, adjustPermit(tx, mixedReason, factTokens(next)-factTokens(cur))
}

// A missing source must not silently clear an unresolved observation.
// Only a new checkpoint for that session can resolve the flag.
func recordMixedPending(tx *sql.Tx, rows []event.UsageEvent, verified bool) error {
	observed := map[string]bool{}
	for _, e := range rows {
		if e.Source == "codex" && e.Codex != nil && (e.Codex.Format >= event.CodexFormat || e.Codex.Unresolved) {
			observed[e.SessionID] = observed[e.SessionID] || e.Codex.Unresolved
		}
	}
	if len(observed) == 0 {
		return nil
	}
	pending, err := tx.Query("SELECT session_id FROM codex_mixed_pending")
	if err != nil {
		return err
	}
	var resolved []string
	for pending.Next() {
		var id string
		if err := pending.Scan(&id); err != nil {
			pending.Close()
			return err
		}
		if bad, ok := observed[id]; verified && ok && !bad {
			resolved = append(resolved, id)
		}
		delete(observed, id)
	}
	pending.Close()
	if err := pending.Err(); err != nil {
		return err
	}
	for _, id := range resolved {
		if _, err := tx.Exec("DELETE FROM codex_mixed_pending WHERE session_id=?", id); err != nil {
			return err
		}
	}
	for id, bad := range observed {
		if bad {
			if err := holdCodex(tx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func holdCodex(tx *sql.Tx, id string) error {
	_, err := tx.Exec("INSERT OR IGNORE INTO codex_mixed_pending VALUES(?)", id)
	return err
}

func (l *Ledger) CodexPending() (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var exists bool
	if err := l.db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='codex_mixed_pending')").Scan(&exists); err != nil || !exists {
		return false, err
	}
	err := l.db.QueryRow("SELECT EXISTS(SELECT 1 FROM codex_mixed_pending)").Scan(&exists)
	return exists, err
}

// A ledger may have imported the index before mixed counters were
// recognized. Preserve outstanding warnings before replacing that index.
func (l *Ledger) MigrateCodexIndex(events []event.UsageEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := migrateCodexIndex(tx, events); err != nil {
		return err
	}
	return tx.Commit()
}

const CodexIndexV4 = "codex_index_v4"

func migrateCodexIndex(tx *sql.Tx, events []event.UsageEvent) error {
	codex.MarkLegacyMixed(events)
	if err := recordMixedPending(tx, events, false); err != nil {
		return err
	}
	_, err := tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES(?, '1')", CodexIndexV4)
	return err
}

// ConfirmArchivedCodex allows a pre-v4 checkpoint to participate in private
// sync only after mixed-counter migration and exact verification against the
// durable ledger. Call after overlaying revisions. No old row proves a cut.
func (l *Ledger) ConfirmArchivedCodex(events []event.UsageEvent) bool {
	var legacy []int
	for i := range events {
		e := &events[i]
		if e.Source == "codex" && (e.Codex == nil || e.Codex.Format < event.CodexFormat) {
			legacy = append(legacy, i)
		}
	}
	if len(legacy) == 0 {
		return true
	}
	if v, err := l.Meta(CodexIndexV4); err != nil || v != "1" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("SELECT payload_hash,skip_request FROM facts WHERE id=? AND NOT EXISTS(SELECT 1 FROM omissions WHERE id=facts.id)")
	if err != nil {
		return false
	}
	defer stmt.Close()
	for _, i := range legacy {
		e := events[i]
		id, ok := Key(e)
		if !ok {
			return false
		}
		var hash string
		var skip bool
		f := factFrom(e, id)
		if stmt.QueryRow(id).Scan(&hash, &skip) != nil || hash != f.Hash || skip != f.Skip {
			return false
		}
	}
	return true
}
