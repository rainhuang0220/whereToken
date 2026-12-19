package ledger

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"github.com/rainhuang0220/whereToken/internal/event"
)

// CodexAmounts keeps diagnostic reasoning separate. It is never added to
// the four measured components when comparing daily totals.
type CodexAmounts struct {
	Miss, CacheRead, CacheCreate, Output, Reasoning, Requests int64
}

// CodexCorrection identifies one active revision. Current is the entire
// local date/model/vendor group. Anchor and NextTotal are raw counter
// vectors, not events to attribute to the correction date.
type CodexCorrection struct {
	ID, Date, Model, Vendor, Reason                       string
	FromVersion, ToVersion                                int
	Before, After, Current, Anchor, Standalone, NextTotal CodexAmounts
	Inclusive                                             bool
	// An immediately preceding inclusive correction is linked, never a
	// second independent debit against the same request.
	PriorID     string
	PriorBefore CodexAmounts
}

func (a *CodexAmounts) add(b CodexAmounts) bool {
	pairs := []struct {
		dst *int64
		n   int64
	}{
		{&a.Miss, b.Miss}, {&a.CacheRead, b.CacheRead}, {&a.CacheCreate, b.CacheCreate},
		{&a.Output, b.Output}, {&a.Reasoning, b.Reasoning}, {&a.Requests, b.Requests},
	}
	for _, p := range pairs {
		if p.n < 0 || *p.dst > math.MaxInt64-p.n {
			return false
		}
		*p.dst += p.n
	}
	return true
}

func codexTokens(f fact) CodexAmounts {
	a := CodexAmounts{f.Miss, f.CacheRead, f.CacheCreate, f.Output, f.Reasoning, 1}
	if f.Derivation == event.CodexReplay || f.Skip {
		a.Requests = 0
	}
	return a
}

func rawCodex(c event.CodexCounts) CodexAmounts {
	return CodexAmounts{c.InputTokens - c.CachedInputTokens, c.CachedInputTokens, c.CacheWriteInputTokens, c.OutputTokens, c.ReasoningOutputTokens, 0}
}

type codexGroup struct{ date, model, vendor string }

// Only plain model and vendor labels may leave the ledger. An unrecognized
// custom path or a free-form label cannot authorize a remote reduction.
var codexLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func safeCodexLabel(s string) bool {
	return s == "" || codexLabel.MatchString(s) && len(s) <= 128 && !secretLabel.MatchString(s)
}

var secretLabel = regexp.MustCompile(`(?i)^(sk-|ghp_|github_pat_|eyJ|wtd_|rollout-)`)

// ActiveCodexCorrections checks the revision, numerical evidence, witnesses
// and the current group in one read transaction. An older ledger with no
// evidence table can only gain evidence by replaying a trusted checkpoint.
func (l *Ledger) ActiveCodexCorrections(loc *time.Location) ([]CodexCorrection, error) {
	if loc == nil {
		return nil, ErrCorrectionRejected
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='codex_revision_evidence')").Scan(&exists); err != nil || !exists {
		return nil, err
	}
	var pending bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM codex_mixed_pending)").Scan(&pending); err != nil || pending {
		return nil, err
	}
	revisions, err := codexHistory(tx, `AND NOT EXISTS(SELECT 1 FROM omissions WHERE id=r.fact_id)`)
	if err != nil {
		return nil, err
	}
	// Include predecessors even when an old binary had no evidence table.
	// A missing proof must not erase a superseded revision from the chain.
	history := map[string][]int{}
	for i, r := range revisions {
		history[r.factID] = append(history[r.factID], i)
	}
	var out []CodexCorrection
	groups := map[codexGroup]CodexAmounts{}
	for _, r := range revisions {
		if !r.active || !r.valid() || !safeCodexLabel(r.after.Model) || !safeCodexLabel(r.after.Vendor) || len(r.after.Vendor) > 32 {
			continue
		}
		proof, present, err := r.readEvidence(tx)
		if err != nil {
			return nil, err
		}
		if !present {
			continue
		}
		ok, err := proof.current(tx)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		date := time.Unix(0, r.after.TS).In(loc).Format("2006-01-02")
		item := CodexCorrection{
			ID: r.id, Date: date, Model: r.after.Model, Vendor: r.after.Vendor, Reason: r.reason,
			FromVersion: r.from, ToVersion: r.to, Before: codexTokens(r.before), After: codexTokens(r.after),
			Anchor: proof.Anchor, NextTotal: proof.NextTotal, Standalone: proof.Standalone, Inclusive: proof.Inclusive,
		}
		chain := history[r.factID]
		if len(chain) != 1 || proof.PriorRevision != 0 {
			if len(chain) != 2 || revisions[chain[1]].rev != proof.PriorRevision {
				continue
			}
			prior := revisions[chain[1]]
			linked, err := r.linkedInclusive(tx, prior, proof)
			if err != nil {
				return nil, err
			}
			if !linked {
				continue
			}
			item.PriorID, item.PriorBefore = prior.id, codexTokens(prior.before)
		}
		out = append(out, item)
		groups[codexGroup{date, item.Model, item.Vendor}] = CodexAmounts{}
	}
	if len(out) == 0 {
		return nil, nil
	}
	// A model group with a missing fact cannot be certified as complete,
	// especially when the only remaining observation is a hidden marker.
	incomplete := map[codexGroup]bool{}
	rows, err := tx.Query(`SELECT ts,model,vendor,miss,cache_read,cache_create,output,reasoning,derivation,quality,payload_hash,
		skip_request OR id IN (SELECT id FROM omissions)
		FROM facts WHERE source='codex' AND derivation<>?`, event.CodexReplay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f fact
		var omitted bool
		if err := rows.Scan(&f.TS, &f.Model, &f.Vendor, &f.Miss, &f.CacheRead, &f.CacheCreate, &f.Output, &f.Reasoning, &f.Derivation, &f.Quality, &f.Hash, &omitted); err != nil {
			return nil, err
		}
		k := codexGroup{time.Unix(0, f.TS).In(loc).Format("2006-01-02"), f.Model, f.Vendor}
		if sum, needed := groups[k]; needed {
			if omitted {
				incomplete[k] = true
				continue
			}
			if hashFact(f) != f.Hash || !sum.add(codexTokens(f)) {
				return nil, ErrCorrectionRejected
			}
			groups[k] = sum
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	verified := out[:0]
	for _, r := range out {
		k := codexGroup{r.Date, r.Model, r.Vendor}
		if !incomplete[k] {
			r.Current = groups[k]
			verified = append(verified, r)
		}
	}
	return verified, nil
}

// Witness references never leave this database. The checksum binds the
// counters to one immutable revision. It is not a device credential.
type codexWitness struct {
	ID, Hash string
	Revision int64
	Version  int
}
type codexEvidence struct {
	PriorRevision                 int64
	Anchor, NextTotal, Standalone CodexAmounts
	Inclusive                     bool
	Witnesses                     []codexWitness
}

func (r codexRevision) checksum(raw []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(r.id+"\x00"+r.reason+"\x00"), raw...)))
}

func witnessFor(tx *sql.Tx, id string) (codexWitness, bool, error) {
	f, version, found, err := loadFact(tx, id)
	if err != nil || !found || f.Source != "codex" || f.Skip || id != "codex\x1f"+f.SessionID+"\x1f"+f.RequestKey || f.Hash != hashFact(f) {
		return codexWitness{}, false, err
	}
	w := codexWitness{ID: id, Hash: f.Hash, Version: version}
	var omitted bool
	err = tx.QueryRow(`SELECT COALESCE(MAX(id),0),EXISTS(SELECT 1 FROM omissions WHERE id=?) FROM revisions WHERE fact_id=?`, id, id).Scan(&w.Revision, &omitted)
	return w, !omitted, err
}
func (p codexEvidence) current(tx *sql.Tx) (bool, error) {
	for _, ref := range p.Witnesses {
		w, ok, err := witnessFor(tx, ref.ID)
		if err != nil || !ok || w != ref {
			return false, err
		}
	}
	return true, nil
}

// Backfill only the latest active automatic revision. An absent rollout or
// a pre-proof index cannot be reconstructed from the amount of a drop.
func recordCodexEvidence(tx *sql.Tx, events []event.UsageEvent) error {
	revisions, err := codexHistory(tx, `AND r.reason IN (?,?,?)
		AND NOT EXISTS(SELECT 1 FROM codex_revision_evidence e WHERE e.revision_id=r.id)
		AND NOT EXISTS(SELECT 1 FROM revisions later WHERE later.fact_id=r.fact_id AND later.id>r.id)`, mixedReason, inclusiveReason, inheritedReason)
	if err != nil || len(revisions) == 0 {
		return err
	}
	wanted := map[string]codexRevision{}
	var parents codex.PrefixIndex
	needParents := false
	for _, r := range revisions {
		if r.active && r.valid() {
			wanted[r.factID] = r
			needParents = needParents || r.reason == inheritedReason
		}
	}
	if needParents {
		parents = codex.IndexPrefixes(events)
	}
	for i, e := range events {
		if e.Source != "codex" || e.Codex == nil || e.Timestamp.IsZero() {
			continue
		}
		id, ok := Key(e)
		if !ok {
			continue
		}
		r, need := wanted[id]
		if !need || factFrom(e, id).Hash != r.after.Hash {
			continue
		}
		proof, ok, err := r.evidence(tx, events, i, parents)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := tx.QueryRow("SELECT COALESCE(MAX(id),0) FROM revisions WHERE fact_id=? AND id<?", r.factID, r.rev).Scan(&proof.PriorRevision); err != nil {
			return err
		}
		raw, err := json.Marshal(proof)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO codex_revision_evidence(revision_id,proof,checksum) VALUES(?,?,?)", r.rev, raw, r.checksum(raw)); err != nil {
			return err
		}
		delete(wanted, id)
		if len(wanted) == 0 {
			break
		}
	}
	return nil
}

func (r codexRevision) evidence(tx *sql.Tx, events []event.UsageEvent, i int, parents codex.PrefixIndex) (proof codexEvidence, ok bool, err error) {
	e := events[i]
	p := e.Codex
	anchor, total, valid := codex.CorrectionCounters(p)
	if !valid {
		return
	}
	proof = codexEvidence{Anchor: rawCodex(anchor), NextTotal: rawCodex(total), Inclusive: p.Inclusive}
	before, after := rawCodex(p.Delta), rawCodex(p.Delta)
	before.Requests, after.Requests = 1, 1
	if !p.Inclusive || r.from == 1 {
		if !before.add(CodexAmounts{Output: before.Reasoning}) {
			return
		}
	}
	if before != codexTokens(r.before) {
		return
	}
	var witnesses []event.UsageEvent
	switch r.reason {
	case mixedReason:
		_, net, valid := codex.MixedAmounts(events, i)
		if !valid || factFrom(net, r.factID).Hash != r.after.Hash || r.from == 2 && !p.Inclusive {
			return
		}
		witnesses = events[i-p.Mixed-1 : i]
		for _, call := range witnesses[1:] {
			q := call.Codex
			if _, _, valid := codex.CorrectionCounters(q); !valid {
				return
			}
			measured := rawCodex(q.Delta)
			if !q.Inclusive && !measured.add(CodexAmounts{Output: measured.Reasoning}) {
				return
			}
			measured.Requests = 1
			if measured != codexTokens(factFrom(call, "")) || !proof.Standalone.add(measured) {
				return
			}
		}
		after = codexTokens(factFrom(net, r.factID))
	case inclusiveReason:
		if !p.Inclusive || p.Mixed != 0 || p.Inherited || before.Reasoning == 0 {
			return
		}
	case inheritedReason:
		if !p.Inherited || e.Model == "" {
			return
		}
		after = rawCodex(p.Last)
		after.Requests = 1
		parent, found := parents.Match(e, anchor)
		if !found {
			return
		}
		if _, _, valid := codex.CorrectionCounters(parent.Codex); !valid {
			return
		}
		witnesses = []event.UsageEvent{parent}
	default:
		return
	}
	if after != codexTokens(r.after) {
		return
	}
	seen := map[string]bool{r.factID: true}
	for _, part := range witnesses {
		k, has := Key(part)
		if !has || seen[k] {
			return
		}
		seen[k] = true
		ref, found, err := witnessFor(tx, k)
		if err != nil || !found || ref.Hash != factFrom(part, k).Hash {
			return proof, false, err
		}
		proof.Witnesses = append(proof.Witnesses, ref)
	}
	return proof, true, nil
}

func (r codexRevision) readEvidence(tx *sql.Tx) (codexEvidence, bool, error) {
	var raw []byte
	var checksum string
	var proof codexEvidence
	err := tx.QueryRow("SELECT proof,checksum FROM codex_revision_evidence WHERE revision_id=?", r.rev).Scan(&raw, &checksum)
	if err == sql.ErrNoRows {
		return proof, false, nil
	}
	if err != nil {
		return proof, false, err
	}
	if checksum != r.checksum(raw) || json.Unmarshal(raw, &proof) != nil {
		return proof, false, ErrCorrectionRejected
	}
	return proof, true, nil
}

// The only supported multi-step history is v1 -> v2 -> v3/v4. The
// terminal replay must prove inclusion itself. This also covers an old
// ledger which recorded the v2 revision before retaining counter proofs.
func (r codexRevision) linkedInclusive(tx *sql.Tx, prior codexRevision, proof codexEvidence) (bool, error) {
	if r.from != 2 || !proof.Inclusive || !prior.valid() || prior.reason != inclusiveReason ||
		prior.rev >= r.rev || prior.factID != r.factID || prior.after.Hash != r.before.Hash {
		return false, nil
	}
	original := codexTokens(r.before)
	if original.Reasoning == 0 || !original.add(CodexAmounts{Output: original.Reasoning}) || original != codexTokens(prior.before) {
		return false, nil
	}
	prev, found, err := prior.readEvidence(tx)
	if err != nil {
		return false, err
	}
	if !found {
		return true, nil
	}
	// The original inherited-prefix candidate was the entire child
	// cumulative reading. A mixed candidate used the same counter base.
	anchor := proof.Anchor
	if r.reason == inheritedReason {
		anchor = CodexAmounts{}
	}
	return prev.PriorRevision == 0 && prev.Inclusive && prev.Anchor == anchor && prev.NextTotal == proof.NextTotal &&
		prev.Standalone == (CodexAmounts{}) && len(prev.Witnesses) == 0, nil
}
