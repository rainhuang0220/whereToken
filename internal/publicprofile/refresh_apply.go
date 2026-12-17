package publicprofile

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// RemoteView is the hosted live envelope the refresh gate needs.
// Snapshot is the accepted projection. Wall is the verified GitHub
// publication when the server sends one. The scan index is not a watermark.
type RemoteView struct {
	Found     bool
	Snapshot  Snapshot
	UpdatedAt time.Time
	WallKnown bool
	Wall      VerifiedWall
	Pending   PendingIntent
}

// PutResult is one projection upload. KeptPrevious means the server
// left the last good snapshot in place. Status is the HTTP status.
// Readme is the server's wall result: materialized, pending, deferred,
// blocked, or coalesced. An empty value is an old server. HTTP 200 is
// not by itself a verified GitHub publication.
type PutResult struct {
	Status             int
	AcceptedSnapshotID string
	KeptPrevious       bool
	Readme             string
	// Reason is set when the server kept the previous projection.
	// "regression" is a lower total. "coverage" is a weaker ledger.
	// An empty reason is an older server and stays a coverage block.
	Reason string
}

// RefreshPublisher uploads one sanitized snapshot. Fetch is the public live
// envelope. Put is PUT /api/v1/sync/public-profile and nothing else.
type RefreshPublisher interface {
	Fetch(ctx context.Context) (RemoteView, error)
	Put(ctx context.Context, body []byte) (PutResult, error)
}

// ErrNotSignedIn means the hosted API rejected the device credential.
// Callers print the existing login hint and do not publish.
var ErrNotSignedIn = errors.New("not signed in")

// Only fixed labels cross into status and scheduler logs.
var ErrRefreshResponse = errors.New("invalid public profile response")

func refreshFailure(err error, write bool) string {
	var dns *net.DNSError
	var timeout net.Error
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, ErrRefreshResponse):
		return "PROFILE_RESPONSE"
	case errors.As(err, &dns):
		return "NETWORK_DNS"
	case errors.As(err, &cert):
		return "NETWORK_TLS"
	case strings.Contains(err.Error(), "proxyconnect"):
		return "NETWORK_PROXY"
	case errors.As(err, &timeout) && timeout.Timeout():
		if write {
			return "UPLOAD_TIMEOUT"
		}
		return "FETCH_TIMEOUT"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "NETWORK_TRUNCATED"
	case write:
		return "NETWORK_UPLOAD"
	default:
		return "NETWORK_FETCH"
	}
}

// RefreshHTTPStatus carries an HTTP status without upstream response text.
type RefreshHTTPStatus int

func (RefreshHTTPStatus) Error() string { return "public profile HTTP request failed" }

// ApplyResult is one refresh attempt. Rejected means the server refused
// the body (4xx); the same bytes must not be sent again in a loop.
// Transport means the last good remote snapshot was left in place.
// Already means a follow-up read showed this snapshot is stored, so
// no further PUT is required. Auth means the device is not signed in.
type ApplyResult struct {
	Decision         Decision
	Rejected         bool
	Transport        bool
	Already          bool
	Auth             bool
	Remote           *Snapshot
	HostedAcceptedAt time.Time
	VerifiedWall     VerifiedWall
	FailureCategory  string
}

// ApplyRefresh fetches the hosted envelope, applies DecideRefresh, and
// PUTs at most once. A transport error reads the envelope again: if that
// snapshot id is already local, the upload is confirmed as stored. GitHub
// publication still requires the matching verified wall.
func ApplyRefresh(ctx context.Context, local Snapshot, now time.Time, offline bool, pub RefreshPublisher) ApplyResult {
	if ctx.Err() != nil {
		return ApplyResult{Decision: FailedRefresh(), Transport: true}
	}
	if offline {
		return ApplyResult{Decision: DecideRefresh(RefreshInput{Local: local, Now: now, Offline: true})}
	}
	if pub == nil {
		return ApplyResult{Decision: FailedRefresh(), Transport: true}
	}
	view, err := pub.Fetch(ctx)
	if errors.Is(err, ErrNotSignedIn) {
		return ApplyResult{Auth: true}
	}
	if err != nil {
		category := refreshFailure(err, false)
		var status RefreshHTTPStatus
		if errors.As(err, &status) {
			category = "PUBLISH"
			if status == http.StatusTooManyRequests {
				category = "RATE_LIMIT"
			}
		}
		return ApplyResult{Decision: FailedRefresh(), Transport: true, FailureCategory: category}
	}
	in := RefreshInput{
		Local:           local,
		Now:             now,
		RemoteUpdatedAt: view.UpdatedAt,
		WallKnown:       view.WallKnown,
		Verified:        view.Wall,
		Pending:         view.Pending,
		Correction:      CorrectionFrom(ctx),
	}
	if view.Found && view.Snapshot.SnapshotID != "" {
		remote := view.Snapshot
		in.Remote = &remote
	}
	attach := func(r ApplyResult) ApplyResult {
		r.HostedAcceptedAt = view.UpdatedAt
		if view.WallKnown {
			r.VerifiedWall = view.Wall
		}
		if view.Found && view.Snapshot.SnapshotID != "" {
			snap := view.Snapshot
			r.Remote = &snap
		}
		return r
	}
	d := DecideRefresh(in)
	if !d.Publish {
		return attach(ApplyResult{Decision: d})
	}
	if view.Found && view.Snapshot.SnapshotID != "" && view.Snapshot.SnapshotID == local.SnapshotID {
		if d.Action == ActionPublishNow && (!in.WallKnown || in.Verified.SnapshotID != local.SnapshotID) {
			d.Publish = false
			d.Phase = PhaseWaiting
			d.Label = "主页更新将重试"
			d.Code = CodePendingGitHub
			d.Action = ActionRetryPending
		}
		return attach(ApplyResult{Decision: d, Already: true})
	}
	if err := Validate(local); err != nil {
		return attach(ApplyResult{Decision: FailedRefresh(), Rejected: true})
	}
	raw, err := Marshal(local)
	if err != nil || Sensitive(string(raw)) {
		return attach(ApplyResult{Decision: FailedRefresh(), Rejected: true})
	}
	res, err := pub.Put(ctx, raw)
	if err != nil || res.Status == 429 || res.Status >= 500 {
		if confirmed, ok := stored(ctx, pub, local.SnapshotID); ok {
			if verifiedSnapshot(confirmed, local) {
				d = Decision{Phase: PhasePublished, Label: "主页已验证", Code: CodeVerified, Action: ActionNoChange}
			} else if d.Action == ActionPublishNow {
				d = Decision{Phase: PhaseWaiting, Label: "主页更新将重试", Code: CodePendingGitHub, Action: ActionRetryPending}
			}
			return ApplyResult{Decision: d, Already: true, Remote: &confirmed.Snapshot,
				HostedAcceptedAt: confirmed.UpdatedAt, VerifiedWall: confirmed.Wall}
		}
		category := "PUBLISH"
		if err != nil {
			category = refreshFailure(err, true)
		} else if res.Status == 429 {
			category = "RATE_LIMIT"
		}
		return attach(ApplyResult{Decision: FailedRefresh(), Transport: true, FailureCategory: category})
	}
	if res.Status == 401 || res.Status == 403 {
		return attach(ApplyResult{Auth: true})
	}
	if res.Status >= 400 {
		return attach(ApplyResult{Decision: FailedRefresh(), Rejected: true})
	}
	if res.KeptPrevious {
		if res.Reason == "regression" {
			return attach(ApplyResult{Decision: skipped("用量回退，保留上次", CodeBlockedRegression)})
		}
		return attach(ApplyResult{Decision: skipped("覆盖变弱，保留上次", CodeBlockedData)})
	}
	result := attach(ApplyResult{Decision: decisionAfterPut(d, res.Readme)})
	if res.AcceptedSnapshotID == local.SnapshotID && local.SnapshotID != "" {
		result.HostedAcceptedAt = now
	}
	if res.Readme == "materialized" {
		actual, err := pub.Fetch(ctx)
		if err != nil || !verifiedSnapshot(actual, local) {
			result.Decision = Decision{Phase: PhaseWaiting, Label: "主页验证将重试", Code: CodePendingGitHub, Action: ActionRetryPending}
			result.FailureCategory = "PUBLISH"
		} else {
			result.VerifiedWall = actual.Wall
			if actual.Snapshot.SnapshotID == local.SnapshotID && !actual.UpdatedAt.IsZero() {
				result.HostedAcceptedAt = actual.UpdatedAt
			}
		}
	}
	return result
}

// decisionAfterPut refuses to call a wall published when the server only
// accepted the snapshot or asked the client to wait. A materialized result
// still requires the caller's verifiedSnapshot read-back before reporting it.
func decisionAfterPut(d Decision, readme string) Decision {
	switch readme {
	case "materialized":
		if d.Code == CodeDateRollover {
			d.Code = CodeVerified
			return d
		}
		out := publishedUsage()
		out.Action = ActionPublishNow
		out.Code = CodeVerified
		return out
	case "pending":
		d.Publish = true
		d.Phase = PhaseWaiting
		d.Label = "接近零点，合并更新"
		d.Code = CodeWaitingCooldown
		d.Action = ActionWaitUntil
		return d
	case "deferred":
		return Decision{Phase: PhaseWaiting, Label: "主页更新将重试", Code: CodePendingGitHub, Action: ActionRetryPending}
	case "blocked", "coalesced", "unchanged":
		if d.Action == ActionPublishNow {
			return skipped("已发布用量未知，保留上次", CodeBlockedData)
		}
		d.Publish = false
		if d.Phase == PhasePublished {
			d.Phase = PhaseSkipped
		}
		return d
	default:
		if d.Phase == PhasePublished {
			d.Phase = PhaseWaiting
			d.Label = "主页待验证"
		}
		return d
	}
}

func verifiedSnapshot(view RemoteView, local Snapshot) bool {
	wall := view.Wall
	total := local.Periods.All.Totals.Total.Value
	return view.WallKnown && wall.Proven && wall.SnapshotID == local.SnapshotID &&
		wall.AsOfDate == local.AsOfDate && !wall.PublishedAt.IsZero() &&
		wall.Total != nil && total != nil && *wall.Total == *total
}

func stored(ctx context.Context, pub RefreshPublisher, id string) (RemoteView, bool) {
	if id == "" || ctx.Err() != nil {
		return RemoteView{}, false
	}
	view, err := pub.Fetch(ctx)
	return view, err == nil && view.Found && view.Snapshot.SnapshotID == id
}

// ParseLiveEnvelope reads the public profile GET body. Unknown fields are
// ignored. Found is false when the snapshot id is empty.
func ParseLiveEnvelope(raw []byte) (RemoteView, error) {
	var env struct {
		Freshness struct {
			UpdatedAt string `json:"updated_at"`
		} `json:"freshness"`
		DataRevision string          `json:"data_revision"`
		Snapshot     json.RawMessage `json:"snapshot"`
		Wall         *struct {
			VerifiedSnapshotID string `json:"verified_snapshot_id"`
			VerifiedAsOfDate   string `json:"verified_as_of_date"`
			VerifiedAt         string `json:"verified_at"`
			VerifiedTotal      *int64 `json:"verified_total"`
			VerifiedLitDays    string `json:"verified_lit_days"`
			PendingSnapshotID  string `json:"pending_snapshot_id"`
			PendingDueAt       string `json:"pending_due_at"`
			PendingFailed      bool   `json:"pending_failed"`
			Phase              string `json:"phase"`
		} `json:"wall"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return RemoteView{}, err
	}
	var snap Snapshot
	if len(env.Snapshot) > 0 && string(env.Snapshot) != "null" {
		if err := json.Unmarshal(env.Snapshot, &snap); err != nil {
			return RemoteView{}, err
		}
	}
	if snap.SnapshotID == "" {
		snap.SnapshotID = env.DataRevision
	}
	view := RemoteView{Found: snap.SnapshotID != "", Snapshot: snap}
	if env.Freshness.UpdatedAt != "" {
		t, err := time.Parse(time.RFC3339, env.Freshness.UpdatedAt)
		if err != nil {
			return RemoteView{}, err
		}
		view.UpdatedAt = t
	}
	if env.Wall != nil {
		view.WallKnown = true
		published := time.Time{}
		if env.Wall.VerifiedAt != "" {
			t, err := time.Parse(time.RFC3339, env.Wall.VerifiedAt)
			if err != nil {
				return RemoteView{}, err
			}
			published = t
		}
		view.Wall = VerifiedWall{
			Proven:      env.Wall.VerifiedSnapshotID != "",
			SnapshotID:  env.Wall.VerifiedSnapshotID,
			Total:       env.Wall.VerifiedTotal,
			AsOfDate:    env.Wall.VerifiedAsOfDate,
			PublishedAt: published,
			LitDays:     env.Wall.VerifiedLitDays,
		}
		due := time.Time{}
		if env.Wall.PendingDueAt != "" {
			t, err := time.Parse(time.RFC3339, env.Wall.PendingDueAt)
			if err != nil {
				return RemoteView{}, err
			}
			due = t
		}
		view.Pending = PendingIntent{
			SnapshotID: env.Wall.PendingSnapshotID,
			DueAt:      due,
			Failed:     env.Wall.PendingFailed || env.Wall.Phase == "failed",
		}
	}
	return view, nil
}
