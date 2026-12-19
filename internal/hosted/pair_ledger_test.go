package hosted

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/cli"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/scan"
)

type testCredentials map[string]string

func (c testCredentials) Get(k string) (string, error) {
	if v, ok := c[k]; ok {
		return v, nil
	}
	return "", credstore.ErrNotFound
}
func (c testCredentials) Set(k, v string) error { c[k] = v; return nil }
func (c testCredentials) Delete(k string) error { delete(c, k); return nil }

// Exercise the real CLI, approvals, bearer resolution, MySQL transactions
// and revocations against an isolated account. Only browser interaction,
// credential storage, and the local usage fixture are substituted.
func TestPairLedgerEndToEnd(t *testing.T) {
	s := readyStore(t)
	ctx := t.Context()
	u, err := s.UpsertGitHubUser(ctx, GitHubIdentity{ID: uniqueGitHubID(t), Login: uniqueID(t)})
	if err != nil {
		t.Fatal(err)
	}
	raw, sess, err := s.CreateSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	auth := authCookies{&http.Cookie{Name: cookieSession, Value: raw}, &http.Cookie{Name: cookieCSRF, Value: sess.CSRFToken}}
	const base = "http://localhost"
	h := NewMux(MuxOptions{Store: s, Config: Config{PublicURL: base}})
	now := time.Now().UTC()
	var amount int64 = 100
	home := testhome.New(t.TempDir())
	creds := testCredentials{}
	run := func(want int, args ...string) {
		t.Helper()
		now = now.Add(2 * time.Second)
		var stderr bytes.Buffer
		a := cli.App{Args: args, Home: home, Creds: creds, Loc: time.UTC, Stdout: io.Discard, Stderr: &stderr, Version: "0.7.27", Now: func() time.Time { return now },
			LookupEnv: func(k string) string {
				if k == "WHERETOKEN_HOSTED_URL" {
					return base
				}
				return ""
			},
			PortraitSeed: func(adapter.Home) string { return "synthetic" },
			Sleep:        func(time.Duration) {},
			Scan: func(adapter.Home) scan.Result {
				return scan.Result{Events: []event.UsageEvent{{Source: "codex", Vendor: "openai", Model: "gpt", Timestamp: time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC), Miss: amount, RequestID: "test", Quality: event.QualityAuthoritative}}}
			},
			OpenURL: func(url string) error {
				body, _ := json.Marshal(map[string]any{"display_code": path.Base(url), "accept": true})
				req := httptest.NewRequest("POST", base+"/api/v1/pair/confirm", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				auth.apply(req)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code >= 300 {
					t.Fatalf("approval %d", w.Code)
				}
				return nil
			},
			HTTPDo: func(r *http.Request) (*http.Response, error) {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w.Result(), nil
			},
		}
		if got := a.Run(); got != want {
			t.Fatalf("%v exit %d: %s", args, got, stderr.String())
		}
		if want != 0 && !strings.Contains(stderr.String(), "--resume-source") {
			t.Fatal("no recovery details", stderr.String())
		}
	}
	check := func(n int, total int64) {
		t.Helper()
		var count int
		var sum int64
		if err := s.db.QueryRow("SELECT COUNT(*),SUM(miss) FROM usage_daily_model WHERE user_id=?", u.ID).Scan(&count, &sum); err != nil || count != n || sum != total {
			t.Fatalf("count %d sum %d err %v", count, sum, err)
		}
	}
	run(0, "login")
	first := creds[credstore.KeyDeviceToken]
	firstSource := creds[credstore.KeyDeviceID]
	check(1, 100)
	run(0, "logout")
	if _, _, err := s.DeviceByToken(ctx, first); err == nil {
		t.Fatal("old bearer retained")
	}
	run(0, "login")
	check(1, 100)
	amount = 135
	run(0, "sync")
	oldToken := creds[credstore.KeyDeviceToken]
	run(0, "login")
	if _, _, e := s.DeviceByToken(ctx, oldToken); e == nil {
		t.Fatal("superseded bearer still active")
	}
	check(1, 135)
	run(0, "logout")
	home = testhome.New(t.TempDir())
	creds = testCredentials{}
	run(cli.ExitFail, "login")
	check(1, 135)
	run(0, "login", "--resume-source", firstSource)
	check(1, 135)
	// Two roots can share a credential backend. An explicit choice must
	// never first enroll a new ledger under that backend's old device.
	home = testhome.New(t.TempDir())
	run(0, "login", "--new-source")
	check(2, 270)
}
