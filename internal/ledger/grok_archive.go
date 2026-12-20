package ledger

import (
	"database/sql"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rainhuang0220/whereToken/internal/event"
)

const grokArchiveReason = "grok_archived_prefix_replay"

// Grok generates both IDs before writing the measurement. Require canonical
// RFC 9562 UUIDv7s. Neither a UUID timestamp nor an equal amount proves a replay.
func grokIDMillis(s string) int64 {
	id, err := uuid.Parse(s)
	if err != nil || id.Version() != 7 || id.Variant() != uuid.RFC4122 || id.String() != s {
		return 0
	}
	sec, ns := id.Time().UnixTime()
	return sec*1000 + ns/int64(time.Millisecond)
}

type grokArchiveRow struct {
	prompt, hash      string
	start, end, calls int64
}

type grokArchiveSession struct {
	id      string
	rows    []grokArchiveRow
	invalid bool
}

func validGrokMeasurement(f fact) bool {
	if f.Model == "" || f.Vendor == "" || f.Reasoning < 0 ||
		f.Quality != string(event.QualityAuthoritative) || f.Derivation != event.DeriveDerived {
		return false
	}
	var total int64
	for _, n := range []int64{f.Miss, f.CacheRead, f.CacheCreate, f.Output} {
		if n < 0 || n > math.MaxInt64-total {
			return false
		}
		total += n
	}
	return total > 0 && hashFact(f) == f.Hash
}

// Only infer lineage in a complete, one-time import of legacy index data.
// Check every Grok row, including those excluded from normal reports. Missing,
// revised, live or explicitly linked evidence disqualifies the entire family.
func grokArchiveCopies(tx *sql.Tx, links map[string]string) (map[string]bool, error) {
	var complete bool
	err := tx.QueryRow(`SELECT count(*)=3 FROM meta WHERE (key='imported' AND value='1')
	 OR (key IN ('import_gaps','import_unkeyed') AND value='0')`).Scan(&complete)
	if err != nil || !complete {
		return nil, err
	}
	linked := map[string]bool{}
	for child, parent := range links {
		linked[child], linked[parent] = true, true
	}
	rows, err := tx.Query(`SELECT f.id,f.session_id,f.request_key,f.model,f.vendor,f.ts,
	 f.miss,f.cache_read,f.cache_create,f.output,f.reasoning,f.quality,f.derivation,f.payload_hash,
	 COALESCE(c.calls,0),f.origin='import' AND f.parser_version=1 AND f.skip_request=0
	 AND (c.fact_id IS NULL OR (c.payload_hash=f.payload_hash AND c.calls>0))
	 AND NOT EXISTS(SELECT 1 FROM omissions o WHERE o.id=f.id)
	 AND NOT EXISTS(SELECT 1 FROM revisions r WHERE r.fact_id=f.id)
	 FROM facts f LEFT JOIN grok_call_counts c ON c.fact_id=f.id
	 WHERE f.source='grok' ORDER BY f.ts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := map[string]*grokArchiveSession{}
	for rows.Next() {
		var f fact
		var eligible bool
		if err := rows.Scan(&f.ID, &f.SessionID, &f.RequestKey, &f.Model, &f.Vendor, &f.TS,
			&f.Miss, &f.CacheRead, &f.CacheCreate, &f.Output, &f.Reasoning, &f.Quality, &f.Derivation, &f.Hash,
			&f.grokCalls, &eligible); err != nil {
			return nil, err
		}
		session := sessions[f.SessionID]
		if session == nil {
			session = &grokArchiveSession{id: f.SessionID, invalid: linked[f.SessionID]}
			sessions[f.SessionID] = session
		}
		req, ok := strings.CutPrefix(f.RequestKey, f.SessionID+":")
		prompt, _, split := strings.Cut(req, ":")
		row := grokArchiveRow{prompt: prompt, hash: f.Hash, start: grokIDMillis(prompt), end: f.TS / int64(time.Millisecond), calls: f.grokCalls}
		if !eligible || !ok || split || row.start <= 0 || row.start >= row.end || f.TS%int64(time.Millisecond) != 0 ||
			f.ID != "grok\x1f"+f.SessionID+"\x1f"+f.RequestKey ||
			!validGrokMeasurement(f) {
			session.invalid = true
		}
		session.rows = append(session.rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// A prompt cannot belong to two different roots, even if one of them
	// would independently look like a complete prefix chain.
	families := map[string][]*grokArchiveSession{}
	seen := map[string]*grokArchiveSession{}
	for _, s := range sessions {
		root := s.rows[0].prompt
		families[root] = append(families[root], s)
		for _, row := range s.rows {
			if prev := seen[row.prompt]; prev != nil && prev.rows[0].prompt != root {
				s.invalid, prev.invalid = true, true
			} else {
				seen[row.prompt] = s
			}
		}
	}
	copies := map[string]bool{}
	for _, family := range families {
		if len(family) < 2 || !completeGrokFamily(family) {
			continue
		}
		for _, s := range family {
			for _, row := range s.rows[:len(s.rows)-1] {
				copies["grok\x1f"+s.id+"\x1f"+s.id+":"+row.prompt] = true
			}
		}
	}
	return copies, nil
}

// Each session adds exactly one new request to the complete history of a
// unique predecessor. All copied requests finished before the session was
// created. Depth decreases strictly to a one-row root, including at forks.
func completeGrokFamily(family []*grokArchiveSession) bool {
	owner := map[string]*grokArchiveSession{}
	for _, s := range family {
		born := grokIDMillis(s.id)
		last := s.rows[len(s.rows)-1]
		if s.invalid || born <= 0 || last.start <= born || owner[last.prompt] != nil {
			return false
		}
		if len(s.rows) > 1 && s.rows[len(s.rows)-2].end >= born {
			return false
		}
		owner[last.prompt] = s
	}
	for _, s := range family {
		prefix := s.rows[:len(s.rows)-1]
		if len(prefix) == 0 {
			continue
		}
		parent := owner[prefix[len(prefix)-1].prompt]
		if parent == nil || !slices.Equal(prefix, parent.rows) {
			return false
		}
	}
	return true
}
