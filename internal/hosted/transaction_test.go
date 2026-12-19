package hosted

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func syncFixture(t *testing.T) (*Store, User, Device, syncagg.Batch) {
	t.Helper()
	st := readyStore(t)
	user, err := st.UpsertGitHubUser(t.Context(), GitHubIdentity{ID: uniqueGitHubID(t), Login: uniqueID(t)})
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := st.InsertDevice(t.Context(), user.ID, DeviceMeta{Label: "test"})
	if err != nil {
		t.Fatal(err)
	}
	row := syncagg.DailyModel{Date: "2026-12-01", Tool: "codex", SourceScope: syncagg.ScopeDeviceLocal, SourceKeyHash: strings.Repeat("f", 64), Vendor: "openai", Model: "gpt", Miss: 10, Output: 4, Revision: 7}
	return st, user, device, syncagg.Batch{SchemaVersion: syncagg.SchemaVersion, IdempotencyKey: uniqueID(t), DeviceID: device.PublicID, Timezone: "Asia/Shanghai", DailyModelUsage: []syncagg.DailyModel{row}}
}

func TestBatchRollbackOnSourceError(t *testing.T) {
	st, u, d, b := syncFixture(t)
	b.Sources = []syncagg.Source{{Tool: "codex", Status: strings.Repeat("x", 100)}}
	if err := st.SyncBatch(t.Context(), u.ID, d.ID, b); err == nil {
		t.Error("ignored source write failure")
	}
	if ok, err := st.HasUsage(t.Context(), u.ID); err != nil || ok {
		t.Errorf("partially committed usage=%t err=%v", ok, err)
	}
	if tz := st.UserTimezone(t.Context(), u.ID); tz != "UTC" {
		t.Errorf("timezone %q after failed batch", tz)
	}
	b.Sources[0].Status = "ok"
	if err := st.SyncBatch(t.Context(), u.ID, d.ID, b); err != nil {
		t.Fatalf("retry after rollback: %v", err)
	}
}

func TestBatchRejectsMetadataAndRevisionClashes(t *testing.T) {
	st, u, d, b := syncFixture(t)
	sync := func() error { return st.SyncBatch(t.Context(), u.ID, d.ID, b) }
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	b.Timezone = "UTC"
	if err := sync(); !errors.Is(err, ErrIdempotency) {
		t.Errorf("metadata changed, got %v", err)
	}
	b.IdempotencyKey = uniqueID(t)
	b.DailyModelUsage[0].Output++
	if err := sync(); !errors.Is(err, ErrRevisionClash) {
		t.Errorf("same revision with changed output, got %v", err)
	}
	b.DailyModelUsage[0].Output--
	b.DailyModelUsage[0].Revision++
	if err := sync(); err != nil {
		t.Fatalf("retry after revision conflict: %v", err)
	}
}

func TestConcurrentBatchRetry(t *testing.T) {
	st, u, d, b := syncFixture(t)
	start := make(chan struct{})
	errs := make(chan error, 8)
	for range 8 {
		go func() { <-start; errs <- st.SyncBatch(t.Context(), u.ID, d.ID, b) }()
	}
	close(start)
	for range 8 {
		if err := <-errs; err != nil {
			t.Errorf("parallel retry: %v", err)
		}
	}
}

func TestStaleIntentCannotReplaceNewerProjection(t *testing.T) {
	st, u, _, _ := syncFixture(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	proj := mustProjection(t, publicprofile.Input{Now: now, Events: []event.UsageEvent{authEvent("codex", "openai", now.Add(-time.Hour), 120)}})
	if err := st.SaveProjection(t.Context(), u.ID, proj.raw, proj.snap); err != nil {
		t.Fatal(err)
	}
	if err := st.SetReadmeApplied(t.Context(), u.ID, proj.snap.SnapshotID); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPublicationIntent(t.Context(), u.ID, "older", "failed", "usage", "github_write", sql.NullTime{}, 1); err != nil {
		t.Fatal(err)
	}
	got, err := st.Projection(t.Context(), u.ID)
	if err != nil || got.DesiredSnapshotID != proj.snap.SnapshotID || got.ReadmeStatus != "applied" {
		t.Fatalf("stale intent changed state %s %s %v", got.DesiredSnapshotID, got.ReadmeStatus, err)
	}
}

func TestUnreadableProjectionBlocksOverwrite(t *testing.T) {
	st, u, d, _ := syncFixture(t)
	_, token, err := st.InsertDevice(t.Context(), u.ID, DeviceMeta{Label: d.Label})
	if err != nil {
		t.Fatal(err)
	}
	h := publishMux(t, newMemGit(publishReadme))
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	proj := mustProjection(t, publicprofile.Input{Now: now, Events: []event.UsageEvent{authEvent("codex", "openai", now.Add(-time.Hour), 120)}})
	if err := st.SaveProjection(t.Context(), u.ID, []byte("{"), proj.snap); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(proj.raw))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code < 500 {
		t.Errorf("unexpected HTTP %d", rec.Code)
	}
	got, err := st.Projection(t.Context(), u.ID)
	if err != nil || string(got.SnapshotJSON) != "{" {
		t.Fatalf("overwrote unreadable baseline: %v", err)
	}
}

func TestGitWriteErrorPreservesRetryPolicy(t *testing.T) {
	s := &server{opts: MuxOptions{Store: readyStore(t)}}
	limited := &GitRateLimitError{Wait: 90 * time.Second}
	_, err := s.finishGit(t.Context(), publishJob{}, limited)
	var rate *GitRateLimitError
	if !errors.As(err, &rate) || rate.Wait != 90*time.Second {
		t.Errorf("lost rate limit %v", err)
	}
	_, err = s.finishGit(t.Context(), publishJob{}, ErrGitAuth)
	if !errors.Is(err, ErrGitAuth) {
		t.Errorf("lost auth category %v", err)
	}
}

func TestConcurrentProjectionUpdatesKeepHighestTotal(t *testing.T) {
	st := readyStore(t)
	login := uniqueID(t)
	token := seedLogin(t, uniqueGitHubID(t), login)
	u, err := st.UserByLogin(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	h := publishMux(t, newMemGit(publishReadme))
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	projection := func(total int64) builtProjection {
		return mustProjection(t, publicprofile.Input{Now: now, Events: []event.UsageEvent{authEvent("codex", "openai", now.Add(-time.Hour), total)}})
	}
	putProjection(t, h, token, projection(100).raw)
	// Hold an uncommitted newer value while a stale uploader attempts to
	// replace it. A locking comparison must see 130 even if the older
	// committed row still says 100 when the request starts.
	tx, err := st.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	newer := projection(130)
	_, err = tx.ExecContext(t.Context(), "UPDATE public_projections SET snapshot_json=?,snapshot_id=?,total_tokens=130,desired_snapshot_id=? WHERE user_id=?", newer.raw, newer.snap.SnapshotID, newer.snap.SnapshotID, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(projection(110).raw))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); h.ServeHTTP(rec, req) }()
	// Allow the second transaction to get as far as the conflicting row.
	// The same invariant applies if it starts after the commit.
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	<-done
	if rec.Code != http.StatusOK || publicSnapshotID(t, h, login) != newer.snap.SnapshotID {
		t.Fatalf("stale PUT: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDifferentDesiredSnapshotIsNotVerified(t *testing.T) {
	row := projectionRow{SnapshotID: "fresh", DesiredSnapshotID: "fresh", ReadmeStatus: "applied"}
	wall := publicprofile.VerifiedWall{SnapshotID: "previous", Proven: true}
	if phase := wallPhase(row, wall); phase == "verified" {
		t.Fatal("verified a candidate that has not reached GitHub")
	}
}

// SaveProjection seeds historical and deliberately malformed rows that
// the production acceptance guard must never allow through an upload.
func (s *Store) SaveProjection(ctx context.Context, userID int64, canonical []byte, snap publicprofile.Snapshot) error {
	return s.withUserTx(ctx, userID, func(tx *sql.Tx) error { return s.writeProjection(ctx, tx, userID, canonical, snap) })
}

func TestLatePublicationDecisionCannotPublishAnotherSnapshot(t *testing.T) {
	st := readyStore(t)
	seedOwner(t)
	owner, err := st.UserByLogin(t.Context(), "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	git := newMemGit(publishReadme)
	s := &server{opts: publishOptions(st, git)}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	makeProjection := func(total int64) builtProjection {
		return mustProjection(t, publicprofile.Input{Now: now, Events: []event.UsageEvent{authEvent("codex", "openai", now.Add(-time.Hour), total)}})
	}
	old, newer := makeProjection(100), makeProjection(120)
	if err := st.SaveProjection(t.Context(), owner.ID, newer.raw, newer.snap); err != nil {
		t.Fatal(err)
	}
	s.publishUsageNow(t.Context(), owner, old.snap, false)
	if git.puts != 0 {
		t.Fatal("older decision published the newer candidate before its own policy check")
	}
}
