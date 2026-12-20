package ledger

import (
	"math"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/event"
)

const grokReplay = "grok_resume_replay_v2"

// ReconcileGrok archives inherited copies as versioned corrections. The
// ancestor must still count, and must have identical prompt, model, time,
// components, quality and derivation. Unrelated sessions never compete.
func (l *Ledger) ReconcileGrok(links map[string]string) (int, int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	archived, err := grokArchiveCopies(tx, links)
	if err != nil || (len(links) == 0 && len(archived) == 0) {
		return 0, 0, err
	}
	type key struct{ session, prompt, hash string }
	rows, err := tx.Query(`SELECT session_id,request_key,payload_hash,id FROM facts f
 WHERE source='grok' AND ts>0 AND derivation<>? AND NOT EXISTS(SELECT 1 FROM omissions o WHERE o.id=f.id)`, grokReplay)
	if err != nil {
		return 0, 0, err
	}
	facts := map[key]string{}
	for rows.Next() {
		var session, req, hash, id string
		if err := rows.Scan(&session, &req, &hash, &id); err != nil {
			rows.Close()
			return 0, 0, err
		}
		if prompt, ok := strings.CutPrefix(req, session+":"); ok && prompt != "" {
			facts[key{session, prompt, hash}] = id
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	const linkedReason = "grok_resumed_subagent_replay"
	permitReason := linkedReason
	var count int
	var tokens int64
	for k, id := range facts {
		if links[k.session] == "" && !archived[id] {
			continue
		}
		seen := map[string]bool{k.session: true}
		duplicate := archived[id]
		for parent := links[k.session]; parent != ""; parent = links[parent] {
			if seen[parent] {
				duplicate = false
				break
			}
			seen[parent] = true
			if facts[key{parent, k.prompt, k.hash}] != "" {
				duplicate = true
			}
		}
		if !duplicate {
			continue
		}
		f, ver, ok, err := loadFact(tx, id)
		if err != nil {
			return 0, 0, err
		}
		if !ok || ver >= 2 || factTokens(f) <= 0 {
			continue
		}
		// An explicit human revert takes precedence over rediscovery.
		var reverted bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM revisions WHERE fact_id=? AND reason LIKE 'revert:%' AND prev_derivation=?)", id, grokReplay).Scan(&reverted); err != nil {
			return 0, 0, err
		}
		if reverted {
			continue
		}
		next := f
		next.Miss, next.CacheRead, next.CacheCreate, next.Output, next.Reasoning = 0, 0, 0, 0, 0
		next.Derivation = grokReplay
		next.Hash = hashFact(next)
		reason := linkedReason
		if archived[id] {
			reason, permitReason = grokArchiveReason, grokArchiveReason
		}
		if err := insertRevision(tx, f, next, ver, 2, reason); err != nil {
			return 0, 0, err
		}
		if err := writeFact(tx, next, 2); err != nil {
			return 0, 0, err
		}
		if factTokens(f) > math.MaxInt64-tokens {
			return 0, 0, ErrCorrectionRejected
		}
		count++
		tokens += factTokens(f)
	}
	if count > 0 {
		// A previous-version process can outlive an upgrade. Its component
		// high-water update must not repopulate a corrected replay. A
		// versioned revert changes the derivation and remains possible.
		if _, err := tx.Exec(`CREATE TRIGGER IF NOT EXISTS grok_resume_v2_guard
			BEFORE UPDATE OF miss, cache_read, cache_create, output, reasoning ON facts
			WHEN OLD.source='grok' AND OLD.derivation='grok_resume_replay_v2'
			  AND NEW.derivation=OLD.derivation AND NEW.parser_version=OLD.parser_version
			BEGIN SELECT RAISE(IGNORE); END`); err != nil {
			return 0, 0, err
		}
		if err := adjustPermit(tx, permitReason, -tokens); err != nil {
			return 0, 0, err
		}
	}
	return count, tokens, tx.Commit()
}

// WithoutGrokReplays applies the same correction to hot cache records,
// parsed events and retained facts. Never edit the underlying scan index.
func (l *Ledger) WithoutGrokReplays(events []event.UsageEvent) ([]event.UsageEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.Query("SELECT id FROM facts WHERE source='grok' AND derivation=?", grokReplay)
	if err != nil {
		return events, err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return events, err
		}
		ids[id] = true
	}
	if err := rows.Err(); err != nil {
		return events, err
	}
	if len(ids) == 0 {
		return events, nil
	}
	out := events[:0]
	for _, e := range events {
		if e.Source == "grok" {
			if id, ok := Key(e); ok && ids[id] {
				continue
			}
		}
		out = append(out, e)
	}
	return out, nil
}
