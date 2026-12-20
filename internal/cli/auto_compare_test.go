package cli

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func TestPrivateInventoryUntrustedAndRetained(t *testing.T) {
	a, pair := autoFixture(t)
	p, err := a.privateProjection(a.Home, pair)
	if err != nil {
		t.Fatal(err)
	}
	row := p.batch.DailyModelUsage[0]
	day := syncagg.DayDigest{Date: row.Date, Hash: syncagg.EmptyVersion, Alternative: syncagg.DayHash(p.batch.DailyModelUsage)}
	src := syncagg.SourceDigest{Tool: row.Tool, Scope: row.SourceScope, SourceKeyHash: row.SourceKeyHash, Version: strings.Repeat("a", 64), Days: []syncagg.DayDigest{day}}
	key, _ := base64.RawURLEncoding.DecodeString(pair.HMAC)
	s := autoStatus{}
	compare := func(sources ...syncagg.SourceDigest) ([]privateDelta, error) {
		return p.compare(syncagg.Inventory{Sources: sources}, key, &s)
	}
	if w, e := compare(src); e != nil || len(w) != 0 || s.Compared != 1 || s.Preserved != 1 {
		t.Fatal("known historical preservation treated as new data")
	}
	if _, e := compare(src, src); e == nil {
		t.Fatal("duplicate scope")
	}
	if _, e := compare(); e == nil {
		t.Fatal("incomplete inventory")
	}
	for _, kind := range []string{"day", "empty", "hash", "version", "scope", "date"} {
		bad := src
		switch kind {
		case "day":
			bad.Days = []syncagg.DayDigest{day, day}
		case "empty":
			bad.Days = nil
		case "hash":
			bad.SourceKeyHash = bad.Version
		case "version":
			bad.Version = ""
		case "scope":
			bad.Scope = syncagg.ScopeAccountGlobal
		case "date":
			bad.Days = []syncagg.DayDigest{{Date: "2026-02-30", Hash: day.Hash}}
		}
		if _, err := compare(bad); err == nil {
			t.Error("unsafe response", kind)
		}
	}
	src.Days[0].Date = "2025-01-01"
	if w, e := compare(src); e != nil || len(w) != 1 || !w[0].Blocked || w[0].CloudOnly != 1 || w[0].LocalOnly != 1 {
		t.Fatal("cross-day displacement accepted")
	}
}
func TestPrivateAutoBoundaries(t *testing.T) {
	for _, kind := range []string{"offline", "alternate", "status", "readonly", "paused", "stale", "empty-reply", "calendar", "rotation", "timeout", "postcheck"} {
		t.Run(kind, func(t *testing.T) {
			a, pair := autoFixture(t)
			if err := a.enableAutoSync(a.Home, pair); err != nil {
				t.Fatal(err)
			}
			calls := 0
			a.HTTPDo = func(r *http.Request) (*http.Response, error) {
				calls++
				if _, ok := r.Context().Deadline(); !ok {
					t.Fatal("unbounded request")
				}
				if r.URL.Path == "/api/v1/sync/inventory" {
					switch kind {
					case "empty-reply":
						return jsonRes(200, map[string]any{})
					case "paused":
						res, err := jsonRes(409, nil)
						res.Header = http.Header{}
						res.Header.Set("X-WhereToken-Sync", "paused")
						return res, err
					case "rotation":
						a.Creds.(*memCreds).m[credstore.KeyDeviceToken] = "rotated"
					case "timeout":
						return nil, errAutoSync
					}
					return jsonRes(200, syncagg.Inventory{Sources: []syncagg.SourceDigest{}})
				}
				if r.URL.Path == "/api/v1/sync/advance" && kind == "stale" {
					return jsonRes(409, nil)
				}
				if r.URL.Path == "/api/v1/sync/advance" && kind == "postcheck" {
					return jsonRes(200, nil)
				}
				t.Fatal("unapproved write")
				return nil, nil
			}
			a.Args = []string{"sync", "auto", "tick"}
			want := 0
			switch kind {
			case "offline":
				a.Args = append(a.Args, "--offline")
			case "alternate":
				a.LookupEnv = func(k string) string {
					if k == "WHERETOKEN_EXTRA_ROOTS" {
						return "fixture"
					}
					return ""
				}
			case "status":
				a.Args = []string{"sync", "auto", "status", "--json"}
			case "calendar":
				a.Loc = time.UTC
			case "readonly":
				a.Args = []string{"sync", "auto", "check", "--json"}
				want = 1
			case "stale":
				want = 2
			case "postcheck":
				want = 3
			default:
				want = 1
			}
			a.Run()
			state := privateStatus(a.Home).State
			if calls != want || state == "verified" || kind == "paused" && state != "paused" || kind == "readonly" && state != "pending" {
				t.Fatal("unexpected exchange", calls, state)
			}
		})
	}
}
