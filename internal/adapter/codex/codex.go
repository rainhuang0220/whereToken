package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/vendor"
)

type Adapter struct{}

func (Adapter) ID() string { return "codex" }

func (Adapter) Discover(home adapter.Home) []adapter.SourceRoot {
	if v := strings.TrimSpace(os.Getenv("CODEX_HOME")); v != "" {
		if st, err := os.Stat(v); err == nil && st.IsDir() {
			return []adapter.SourceRoot{{ID: "codex", Path: v}}
		}
	}
	p := home.DotDir("codex")
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return []adapter.SourceRoot{{ID: "codex", Path: p}}
	}
	return nil
}

// Worktrees contain arbitrary project checkouts, including copies of
// rollout test data. Scope the exclusion to the top-level Codex worktrees
// directory so nested directories in real archives remain readable.
func inWorktrees(root, path string) bool {
	return strings.HasPrefix(filepath.Clean(path), filepath.Join(root, "worktrees")+string(filepath.Separator))
}

// SkipCachedRollout applies the same boundary to pre-upgrade index rows.
// Keep deleted files outside the worktree and entries from other adapters.
func SkipCachedRollout(home adapter.Home) func(string) bool {
	root := home.DotDir("codex")
	custom := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	return func(path string) bool {
		return isRollout(path) && (inWorktrees(root, path) || (custom != "" && inWorktrees(custom, path)))
	}
}

func (Adapter) Parse(root adapter.SourceRoot, emit func(event.UsageEvent), emitTurn func(event.TurnEvent)) error {
	var first error
	var rows []event.UsageEvent
	collect := func(e event.UsageEvent) { rows = append(rows, e) }
	defer func() {
		if first == nil {
			Reconcile(rows)
		}
		for _, e := range rows {
			emit(e)
		}
	}()
	visited := map[string]struct{}{}
	liveSessions := map[string]struct{}{}
	emitLive := func(e event.UsageEvent) {
		if e.SessionID != "" {
			liveSessions[e.SessionID] = struct{}{}
		}
		collect(e)
	}
	emitLiveTurn := func(t event.TurnEvent) {
		if t.SessionID != "" {
			liveSessions[t.SessionID] = struct{}{}
		}
		emitTurn(t)
	}
	err := filepath.WalkDir(root.Path, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(root.Path, "worktrees") {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() == "auth.json" {
			return nil
		}
		if !isRollout(path) {
			return nil
		}
		visited[path] = struct{}{}
		if e := parseRollout(path, root, emitLive, emitLiveTurn); e != nil && first == nil {
			first = e
		}
		return nil
	})
	if err != nil {
		first = err
		return err
	}
	replayDeletedRollouts(root.Path, visited, liveSessions, collect, emitTurn)
	return first
}

// replayDeletedRollouts emits normalized events for rollout files this machine
// already parsed and Codex later deleted. A live file is authoritative and is
// not added twice. A session id that is still on disk is not replayed. No
// index means nothing is invented.
func replayDeletedRollouts(root string, visited map[string]struct{}, liveSessions map[string]struct{}, emit func(event.UsageEvent), emitTurn func(event.TurnEvent)) {
	for _, blob := range index.AbsentUnder(root) {
		if _, ok := visited[blob.Path]; ok {
			continue
		}
		if inWorktrees(root, blob.Path) || !isRollout(blob.Path) {
			continue
		}
		if _, err := os.Stat(blob.Path); !os.IsNotExist(err) {
			continue
		}
		for _, e := range blob.Events {
			if e.SessionID != "" {
				if _, ok := liveSessions[e.SessionID]; ok {
					continue
				}
			}
			emit(e)
		}
		if emitTurn == nil {
			continue
		}
		for _, t := range blob.Turns {
			if t.SessionID != "" {
				if _, ok := liveSessions[t.SessionID]; ok {
					continue
				}
			}
			emitTurn(t)
		}
	}
}

func isRollout(path string) bool {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") {
		return false
	}
	slash := filepath.ToSlash(path)
	return strings.Contains(slash, "/sessions/") || strings.Contains(slash, "/archived_sessions/")
}

type tokenUsage event.CodexCounts

func (u tokenUsage) advances(prev tokenUsage) bool {
	return u.InputTokens > prev.InputTokens ||
		u.CachedInputTokens > prev.CachedInputTokens ||
		u.CacheWriteInputTokens > prev.CacheWriteInputTokens ||
		u.OutputTokens > prev.OutputTokens ||
		u.ReasoningOutputTokens > prev.ReasoningOutputTokens
}

type rolloutLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type eventPayload struct {
	Type string `json:"type"`
	Info struct {
		Total *tokenUsage `json:"total_token_usage"`
		Last  *tokenUsage `json:"last_token_usage"`
	} `json:"info"`
}

type turnPayload struct {
	Model string `json:"model"`
}

type itemPayload struct {
	Type string `json:"type"`
	Role string `json:"role"`
}

func parseRollout(path string, root adapter.SourceRoot, emit func(event.UsageEvent), emitTurn func(event.TurnEvent)) error {
	evs, turns, _, err := index.LoadOrReplay("codex", path, func(f *os.File) ([]event.UsageEvent, []event.TurnEvent, int64, error) {
		return parseRolloutFile(f, path, root)
	})
	return index.Forward(evs, turns, err, emit, emitTurn)
}

func parseRolloutFile(f *os.File, path string, root adapter.SourceRoot) ([]event.UsageEvent, []event.TurnEvent, int64, error) {
	r := bufio.NewReaderSize(f, 1<<20)
	st := &rolloutState{}
	var evs []event.UsageEvent
	var turns []event.TurnEvent
	for {
		b, err := r.ReadBytes('\n')
		if len(b) > 0 {
			if b[len(b)-1] == '\n' {
				b = b[:len(b)-1]
			}
			if len(b) > 0 && b[len(b)-1] == '\r' {
				b = b[:len(b)-1]
			}
			if len(b) > 0 {
				handleRolloutLine(b, path, root, st, func(e event.UsageEvent) {
					evs = append(evs, e)
				}, func(t event.TurnEvent) {
					turns = append(turns, t)
				})
			}
		}
		if err == io.EOF {
			return evs, turns, 0, nil
		}
		if err != nil {
			return evs, turns, 0, err
		}
	}
}

type rolloutState struct {
	prevTotal tokenUsage
	haveTotal bool
	lastSeen  tokenUsage
	haveLast  bool
	model     string
	seq       int
}

func handleRolloutLine(b []byte, path string, root adapter.SourceRoot, st *rolloutState, emit func(event.UsageEvent), emitTurn func(event.TurnEvent)) {
	var rec rolloutLine
	if err := json.Unmarshal(b, &rec); err != nil {
		return
	}
	ts, _ := time.Parse(time.RFC3339, rec.Timestamp)
	switch rec.Type {
	case "turn_context":
		var p turnPayload
		if err := json.Unmarshal(rec.Payload, &p); err == nil && p.Model != "" {
			st.model = p.Model
		}
	case "event_msg":
		var p eventPayload
		if err := json.Unmarshal(rec.Payload, &p); err != nil || p.Type != "token_count" {
			return
		}
		if p.Info.Total != nil {
			cur := *p.Info.Total
			if st.haveTotal && !cur.advances(st.prevTotal) {
				return
			}
			deltaFrom := tokenUsage{}
			if st.haveTotal {
				deltaFrom = st.prevTotal
			}
			emitUsage(path, root, st.model, ts, &st.seq, deltaFrom, cur, proof(deltaFrom, cur, p.Info.Last, !st.haveTotal), emit)
			st.prevTotal = cur
			st.haveTotal = true
			return
		}
		if p.Info.Last != nil {
			cur := *p.Info.Last
			if st.haveLast && cur == st.lastSeen {
				return
			}
			ev := proof(tokenUsage{}, cur, nil, false)
			ev.Total = event.CodexCounts{}
			emitUsage(path, root, st.model, ts, &st.seq, tokenUsage{}, cur, ev, emit)
			st.lastSeen = cur
			st.haveLast = true
			if !st.haveTotal {
				st.prevTotal = cur
				st.haveTotal = true
			}
		}
	case "response_item":
		var p itemPayload
		if err := json.Unmarshal(rec.Payload, &p); err != nil {
			return
		}
		if p.Type == "message" && p.Role == "user" {
			emitTurn(event.TurnEvent{
				Source:    "codex",
				SessionID: strings.TrimSuffix(filepath.Base(path), ".jsonl"),
				Timestamp: ts,
			})
		}
	}
}

func emitUsage(path string, root adapter.SourceRoot, model string, ts time.Time, seq *int, prev, cur tokenUsage, evidence *event.CodexProof, emit func(event.UsageEvent)) {
	inDelta := cur.InputTokens - prev.InputTokens
	cachedDelta := cur.CachedInputTokens - prev.CachedInputTokens
	writeDelta := cur.CacheWriteInputTokens - prev.CacheWriteInputTokens
	outDelta := cur.OutputTokens - prev.OutputTokens
	reasonDelta := cur.ReasoningOutputTokens - prev.ReasoningOutputTokens
	if inDelta < 0 {
		inDelta = 0
	}
	if cachedDelta < 0 {
		cachedDelta = 0
	}
	if writeDelta < 0 {
		writeDelta = 0
	}
	if outDelta < 0 {
		outDelta = 0
	}
	if reasonDelta < 0 {
		reasonDelta = 0
	}
	miss := inDelta - cachedDelta
	if miss < 0 {
		miss = 0
	}
	// Normalize at first ingestion, before the per-file ledger checkpoint.
	// Preserve the old convention only where inclusive output is unproven.
	output := outDelta + reasonDelta
	if evidence.Inclusive {
		output = outDelta
	}
	*seq++
	emit(event.UsageEvent{
		Codex:       evidence,
		Source:      "codex",
		Vendor:      vendor.Lookup(model, ""),
		SourceRoot:  root.Path,
		RequestID:   fmt.Sprintf("%s:%d", path, *seq),
		SessionID:   strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		Model:       model,
		Timestamp:   ts,
		Miss:        miss,
		CacheRead:   cachedDelta,
		CacheCreate: writeDelta,
		Output:      output,
		Reasoning:   reasonDelta,
		Quality:     event.QualityAuthoritative,
		Derivation:  event.DeriveDerived,
	})
}
