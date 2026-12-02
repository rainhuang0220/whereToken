package hosted

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/publicprofile"
)

func TestVerifiedLitDaysUpgradeUsesTheVerifiedSnapshot(t *testing.T) {
	base := readyStore(t)
	ctx := context.Background()
	if _, err := base.db.ExecContext(ctx, `CREATE DATABASE IF NOT EXISTS wt_lit_upgrade`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = base.db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS wt_lit_upgrade`)
	})
	upDSN := strings.Replace(sharedTestDSN, "/wheretoken?", "/wt_lit_upgrade?", 1)
	if upDSN == sharedTestDSN {
		t.Fatal("test DSN has no database name to replace")
	}
	db, err := sql.Open("mysql", upDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	up := &Store{db: db}
	if _, err := db.ExecContext(ctx, `
CREATE TABLE public_projections (
  user_id BIGINT NOT NULL,
  snapshot_json MEDIUMBLOB NOT NULL,
  snapshot_id VARCHAR(80) NOT NULL,
  total_tokens BIGINT NOT NULL,
  updated_at DATETIME NOT NULL,
  PRIMARY KEY (user_id)
)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
CREATE TABLE public_presentations (
  user_id BIGINT NOT NULL,
  palette VARCHAR(32) NOT NULL,
  revision VARCHAR(80) NOT NULL,
  asset_revision VARCHAR(80) NOT NULL,
  preview_light MEDIUMBLOB NOT NULL,
  preview_dark MEDIUMBLOB NOT NULL,
  readme_cache_key VARCHAR(160) NOT NULL DEFAULT '',
  readme_snapshot_id VARCHAR(80) NOT NULL DEFAULT '',
  readme_materialized_at DATETIME NULL,
  verified_snapshot_id VARCHAR(80) NULL,
  verified_total_tokens BIGINT NULL,
  verified_as_of_date VARCHAR(10) NULL,
  updated_at DATETIME NOT NULL,
  PRIMARY KEY (user_id)
)`); err != nil {
		t.Fatal(err)
	}
	if err := up.ensureColumns(ctx); err != nil {
		t.Fatal(err)
	}
	if err := up.ensureColumns(ctx); err != nil {
		t.Fatal(err)
	}
	var cols int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'public_presentations' AND COLUMN_NAME = 'verified_lit_days'`).Scan(&cols); err != nil || cols != 1 {
		t.Fatalf("column after upgrade cols=%d err=%v", cols, err)
	}
	verified := litSnapshot("sha256:verified", "2026-12-02", 22_660_000_000, "2026-12-01")
	candidate := litSnapshot("sha256:candidate", "2026-12-02", 22_661_214_571, "2026-12-01", "2026-12-02")
	rawVerified, _ := json.Marshal(verified)
	rawCandidate, _ := json.Marshal(candidate)
	now := time.Date(2026, 12, 2, 2, 57, 26, 0, time.UTC)
	svg := []byte(`<svg><rect class="day" fill="#4A84E3"/><rect class="day" fill="#D1D9E0"/></svg>`)
	insertWall := func(user int64, raw []byte, id string, total int64, light []byte) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `INSERT INTO public_projections (user_id, snapshot_json, snapshot_id, total_tokens, updated_at) VALUES (?,?,?,?,?)`, user, raw, id, total, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO public_presentations (user_id, palette, revision, asset_revision, preview_light, preview_dark, readme_cache_key, readme_snapshot_id, readme_materialized_at, verified_snapshot_id, verified_total_tokens, verified_as_of_date, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			user, "cobalt", "rev", "asset", light, light, "cache", "sha256:verified", now, "sha256:verified", int64(22_660_000_000), "2026-12-02", now); err != nil {
			t.Fatal(err)
		}
	}
	insertWall(1, rawVerified, verified.SnapshotID, 22_660_000_000, svg)
	insertWall(2, rawCandidate, candidate.SnapshotID, 22_661_214_571, svg)
	if err := up.backfillVerifiedLitDays(ctx); err != nil {
		t.Fatal(err)
	}
	if err := up.backfillVerifiedLitDays(ctx); err != nil {
		t.Fatal(err)
	}
	var got sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT verified_lit_days FROM public_presentations WHERE user_id=1`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !got.Valid || got.String != "v1:2026-12-01" {
		t.Fatalf("verified baseline %v", got)
	}
	var drifted sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT verified_lit_days FROM public_presentations WHERE user_id=2`).Scan(&drifted); err != nil {
		t.Fatal(err)
	}
	if drifted.Valid && drifted.String != "" {
		t.Fatalf("candidate was stored as the baseline: %s", drifted.String)
	}
	srv := &server{opts: MuxOptions{Store: up, Now: func() time.Time { return now.Add(8 * time.Hour) }}}
	wall := srv.wallForDecision(ctx, 2)
	if wall.LitDays != "v1:2026-12-01" {
		t.Fatalf("preview baseline %q", wall.LitDays)
	}
	decision := publicprofile.DecidePublication(publicprofile.PublicationInput{
		Candidate: candidate,
		Verified:  wall,
		Now:       now.Add(8 * time.Hour),
	})
	if decision.Action != publicprofile.ActionPublishNow || decision.Reason != publicprofile.ReasonActivity {
		t.Fatalf("december 2 should publish below 10M: %+v", decision)
	}
	plain := srv.verifiedWall(ctx, 1)
	if plain.LitDays != "v1:2026-12-01" {
		t.Fatalf("stored baseline %q", plain.LitDays)
	}
}

func litSnapshot(id, asOf string, total int64, lit ...string) publicprofile.Snapshot {
	states := make([]string, 2)
	values := make([]int64, 2)
	dates := []string{"2026-12-01", "2026-12-02"}
	litSet := map[string]bool{}
	for _, day := range lit {
		litSet[day] = true
	}
	for i, day := range dates {
		if litSet[day] {
			states[i] = publicprofile.CellActive
			values[i] = 1
		} else {
			states[i] = publicprofile.CellUnknown
		}
	}
	n := total
	return publicprofile.Snapshot{
		SnapshotID: id,
		DataStatus: publicprofile.StatusAvailable,
		AsOfDate:   asOf,
		Periods: publicprofile.Periods{All: publicprofile.Period{Totals: publicprofile.Totals{Total: publicprofile.Component{
			Value: &n, Status: publicprofile.StatusAvailable,
		}}}},
		Activity: publicprofile.Activity{
			Dates:  dates,
			Series: []publicprofile.Series{{Dimension: "all", Metric: publicprofile.MetricTokens, States: states, Values: values}},
		},
	}
}
