// Package qoder consumes completed usage records. Credits are a separate
// billing unit. Some releases redact every token counter on charged calls.
package qoder

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/index"
	"github.com/rainhuang0220/whereToken/internal/vendor"
)

type Adapter struct{}

func (Adapter) ID() string { return "qoder" }
func (Adapter) Discover(h adapter.Home) []adapter.SourceRoot {
	p := filepath.Join(h.DotDir("qoder"), "projects")
	if st, err := os.Lstat(p); err == nil && st.IsDir() {
		return []adapter.SourceRoot{{ID: "qoder", Path: p}}
	}
	return nil
}

type record struct {
	Type, SessionID, Timestamp string
	Message                    struct {
		Role, Model string
		Usage       *struct {
			ID      string   `json:"request_id"`
			Input   *int64   `json:"input_tokens"`
			Output  *int64   `json:"output_tokens"`
			Read    *int64   `json:"cache_read_input_tokens"`
			Create  *int64   `json:"cache_creation_input_tokens"`
			Credits *float64 `json:"credits"`
		}
	}
}

var modelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+_.:-]{0,126}$`)

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func parse(f *os.File) ([]event.UsageEvent, []event.TurnEvent, int64, error) {
	var events []event.UsageEvent
	n, err := index.ScanJSONL(f, func(line []byte, _ int64) error {
		var r record
		if json.Unmarshal(line, &r) != nil || r.Type != "assistant" || r.Message.Role != "assistant" || r.SessionID == "" {
			return nil
		}
		ts, err := time.Parse(time.RFC3339Nano, r.Timestamp)
		u := r.Message.Usage
		if err != nil || u == nil || u.ID == "" {
			return nil
		}
		model := r.Message.Model
		if !modelID.MatchString(model) || strings.HasPrefix(model, "eyJ") || strings.HasPrefix(model, "sk-") {
			model = ""
		}
		e := event.UsageEvent{Source: "qoder", Vendor: vendor.Lookup(model, ""), Model: model, Timestamp: ts.UTC(), SessionID: digest(r.SessionID), RequestID: digest(u.ID), Derivation: event.DeriveRaw, Quality: event.QualityDegraded}
		if u.Credits != nil && *u.Credits >= 0 && *u.Credits < 1e12 {
			e.QoderCredits = u.Credits
		}
		var sum int64
		complete := true
		for _, v := range []*int64{u.Input, u.Output, u.Read, u.Create} {
			if v == nil || *v < 0 || *v > math.MaxInt64-sum {
				complete = false
				break
			}
			sum += *v
		}
		if complete && sum > 0 {
			e.Miss, e.Output, e.CacheRead, e.CacheCreate = *u.Input, *u.Output, *u.Read, *u.Create
			e.Quality = event.QualityAuthoritative
		}
		events = append(events, e)
		return nil
	})
	return events, nil, n, err
}
func (Adapter) Parse(root adapter.SourceRoot, emit func(event.UsageEvent), _ func(event.TurnEvent)) error {
	var first error
	seen := map[string]event.UsageEvent{}
	var order []string
	err := filepath.WalkDir(root.Path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root.Path, p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if len(parts) > 3 || len(parts) == 3 && parts[2] != "subagents" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".jsonl") || !(len(parts) == 2 || len(parts) == 4 && parts[2] == "subagents") {
			return nil
		}
		evs, _, _, err := index.LoadOrParse("qoder", p, parse)
		if err != nil {
			first = errors.New("qoder: usage file unavailable")
		}
		for _, e := range evs {
			prev, ok := seen[e.RequestID]
			if !ok {
				order = append(order, e.RequestID)
			}
			if !ok || prev.Quality == event.QualityDegraded && e.Quality == event.QualityAuthoritative {
				seen[e.RequestID] = e
			}
		}
		return nil
	})
	for _, id := range order {
		emit(seen[id])
	}
	if err != nil {
		return errors.New("qoder: projects unavailable")
	}
	return first
}
