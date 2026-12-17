package hosted

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
)

func TestVerifiedViewDuringMidnightHold(t *testing.T) {
	st := readyStore(t)
	git := newMemGit(publishReadme)
	loc := time.FixedZone("owner", 8*3600)
	now := time.Date(2026, 12, 16, 19, 0, 0, 0, loc)
	prev := st.now
	t.Cleanup(func() { st.now = prev })
	st.now = func() time.Time { return now }
	opts := publishOptions(st, git)
	opts.Now = st.now
	h, s := newMux(opts)
	device, _, _ := seedOwner(t)
	ctx := context.Background()
	user, err := st.UserByLogin(ctx, "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	at := now.Add(-time.Hour)
	put := func(tokens int64, status string) string {
		p := mustProjection(t, publicprofile.Input{Now: now, Loc: loc, Version: "test", Events: []event.UsageEvent{authEvent("claude", "anthropic", at, tokens)}})
		if got := putProjection(t, h, device, p.raw); got["readme"] != status {
			t.Fatalf("put %v", got)
		}
		return p.snap.SnapshotID
	}
	read := func(id string, status int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/rainhuang0220?view=verified", nil))
		if rec.Code != status {
			t.Fatalf("verified status=%d want %d", rec.Code, status)
		}
		if status != 200 {
			return
		}
		got, err := publicprofile.ParseLiveEnvelope(rec.Body.Bytes())
		if err != nil || got.Snapshot.SnapshotID != id || got.Wall.SnapshotID != id || got.Wall.Total == nil || *got.Wall.Total != publicprofile.TotalTokens(got.Snapshot) || got.Wall.AsOfDate != got.Snapshot.AsOfDate || !got.Pending.DueAt.IsZero() {
			t.Fatalf("inconsistent verified view %v %s vs %s", err, got.Snapshot.SnapshotID, id)
		}
	}
	first := put(1_000_000, "materialized")
	read(first, 200)
	if _, err := st.db.Exec("UPDATE public_presentations SET verified_snapshot_json=NULL WHERE user_id=?", user.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(3 * time.Hour)
	second := put(2_000_000, "pending")
	read(first, 200)
	if publicSnapshotID(t, h, user.Login) != second {
		t.Fatal("client lost latest accepted projection")
	}
	if _, err := st.db.Exec("UPDATE public_presentations SET verified_snapshot_json='{}' WHERE user_id=?", user.ID); err != nil {
		t.Fatal(err)
	}
	read("", http.StatusServiceUnavailable)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	read("", http.StatusServiceUnavailable)
	now = now.Add(3 * time.Hour)
	s.retryFailedReadmes(ctx)
	read(second, 200)
	writes := git.puts
	s.retryFailedReadmes(ctx)
	if git.puts != writes {
		t.Fatal("duplicate publication")
	}
}
