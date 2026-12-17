package publicprofile

import "time"

// Publication actions are the only outputs of DecidePublication.
const (
	ActionPublishNow   = "PUBLISH_NOW"
	ActionWaitUntil    = "WAIT_UNTIL"
	ActionNoChange     = "NO_CHANGE"
	ActionRetryPending = "RETRY_PENDING"
	ActionBlocked      = "BLOCKED"
)

// Publication reasons are stable machine labels. They are not log payloads.
const (
	ReasonUsage           = "usage"
	ReasonDate            = "date"
	ReasonTheme           = "theme"
	ReasonFirst           = "first"
	ReasonRetry           = "retry"
	ReasonCooldown        = "cooldown"
	ReasonDelta           = "delta"
	ReasonCoverage        = "coverage"
	ReasonUnavailable     = "unavailable"
	ReasonEarlierDate     = "earlier_date"
	ReasonUnknownVerified = "unknown_verified"
	ReasonNegative        = "negative"
	ReasonCorrection      = "correction"
	ReasonOffline         = "offline"
	ReasonSame            = "same"
	ReasonActivity        = "activity"
)

// VerifiedWall is the last GitHub wall publication that was independently
// checked against the remote README and both SVGs. Proven means a snapshot
// id was verified. Total and AsOfDate stay unset when that identity cannot
// be tied to an exact raw total or calendar date. A nil total is unknown,
// never zero.
type VerifiedWall struct {
	Proven        bool
	SnapshotID    string
	Total         *int64
	AsOfDate      string
	PublishedAt   time.Time
	CacheKey      string
	AssetRevision string
	// LitDays is EncodeLitDays of the verified snapshot. Empty means the
	// published cells are unknown, not a wall with no active days.
	LitDays string
}

// PendingIntent is the one desired GitHub publication for an owner.
// DueAt is the absolute instant the publication may run. Failed means a
// previous attempt did not verify, so a later snapshot coalesces onto this
// intent instead of starting a second commit.
type PendingIntent struct {
	SnapshotID string
	DueAt      time.Time
	Reason     string
	Failed     bool
}

// PublicationInput is the pure wall gate. Candidate is the snapshot that
// would be written. Accepted is the latest hosted projection, used for
// coverage. Verified is the GitHub watermark. Now and PublishedAt are
// absolute instants. AsOfDate values are owner-local calendar dates.
type PublicationInput struct {
	Candidate   Snapshot
	Accepted    *Snapshot
	Verified    VerifiedWall
	Pending     PendingIntent
	Now         time.Time
	ThemeChange bool
	Offline     bool
	// FromWorker is the hosted maintenance path. A failed intent then
	// publishes the latest candidate. A coalescing client PUT leaves the
	// same intent as RETRY_PENDING so intermediate snapshots do not each
	// open a GitHub commit.
	FromWorker bool
	// Correction is the ledger permit for one evidenced drop. It does not
	// bypass coverage loss, an earlier date, or an ordinary scan.
	Correction Correction
}

// PublicationDecision is one policy result. DueAt is set for WAIT_UNTIL.
type PublicationDecision struct {
	Action string
	DueAt  time.Time
	Reason string
	Code   string
	// Detail names catalog agent ids when coverage blocks the candidate.
	Detail string
}

// DecidePublication chooses whether the candidate may update the GitHub
// activity wall. A lower total is blocked before a date rollover, so a new
// local day cannot publish a regression. Daily rollover of an equal or
// higher total wins over the usage gate. Same-day growth requires a raw
// 0.01M increase below 1B or 0.01B at/above 1B. A qualifying increase
// within four owner-local hours of midnight is coalesced with that rollover.
// A failed pending intent is retried without that same-day gate. Theme
// publication is explicit and immediate. A newly measured active day
// publishes on its own, including a first token below the usage gate.
// Missing totals stay missing. An unknown activity baseline does not.
func DecidePublication(in PublicationInput) PublicationDecision {
	if in.Offline {
		return PublicationDecision{Action: ActionBlocked, Reason: ReasonOffline, Code: CodeOffline}
	}
	total := tokenValue(in.Candidate)
	if (in.Candidate.DataStatus != StatusAvailable && in.Candidate.DataStatus != StatusPartial) || total == nil {
		return PublicationDecision{Action: ActionBlocked, Reason: ReasonUnavailable, Code: CodeBlockedData}
	}
	if in.Accepted != nil && in.Accepted.SnapshotID != "" && in.Accepted.SnapshotID != in.Candidate.SnapshotID {
		if !ShouldReplaceProjection(*in.Accepted, in.Candidate) {
			return PublicationDecision{Action: ActionBlocked, Reason: ReasonCoverage, Code: CodeBlockedData, Detail: lostProviderIDs(*in.Accepted, in.Candidate)}
		}
	}
	if in.Verified.Proven && in.Verified.Total != nil && *total < *in.Verified.Total && !in.Correction.Explains(*in.Verified.Total, *total) {
		return PublicationDecision{Action: ActionBlocked, Reason: ReasonNegative, Code: CodeBlockedRegression}
	}
	if in.Verified.Proven && validLocalDate(in.Verified.AsOfDate) && validLocalDate(in.Candidate.AsOfDate) && earlierLocalDate(in.Candidate.AsOfDate, in.Verified.AsOfDate) {
		return PublicationDecision{Action: ActionNoChange, Reason: ReasonEarlierDate, Code: CodeSkippedDelta}
	}
	if in.Verified.Proven && in.Verified.Total != nil && *total < *in.Verified.Total && in.Correction.Explains(*in.Verified.Total, *total) {
		return PublicationDecision{Action: ActionPublishNow, Reason: ReasonCorrection, Code: CodePublished}
	}
	if in.ThemeChange {
		return PublicationDecision{Action: ActionPublishNow, Reason: ReasonTheme, Code: CodePublished}
	}
	if dateRollover(in.Verified, in.Candidate) {
		if in.Verified.Total == nil {
			return PublicationDecision{Action: ActionBlocked, Reason: ReasonUnknownVerified, Code: CodeBlockedData}
		}
		return PublicationDecision{Action: ActionPublishNow, Reason: ReasonDate, Code: CodeDateRollover}
	}
	if retryable(in) {
		if in.FromWorker {
			return PublicationDecision{Action: ActionPublishNow, Reason: ReasonRetry, Code: CodePendingGitHub}
		}
		return PublicationDecision{Action: ActionRetryPending, Reason: ReasonRetry, Code: CodePendingGitHub}
	}
	if !in.Verified.Proven || in.Verified.SnapshotID == "" {
		return PublicationDecision{Action: ActionPublishNow, Reason: ReasonFirst, Code: CodePublished}
	}
	if in.Candidate.SnapshotID != "" && in.Candidate.SnapshotID == in.Verified.SnapshotID {
		return PublicationDecision{Action: ActionNoChange, Reason: ReasonSame, Code: CodeSkippedDelta}
	}
	if in.Verified.Total == nil {
		return PublicationDecision{Action: ActionBlocked, Reason: ReasonUnknownVerified, Code: CodeBlockedData}
	}
	if NewlyLit(in.Verified.LitDays, in.Candidate) {
		return PublicationDecision{Action: ActionPublishNow, Reason: ReasonActivity, Code: CodePublished}
	}
	ownerNow := in.Now
	if offset := in.Candidate.OwnerUTCOffsetMinutes; offset != nil && *offset >= -840 && *offset <= 840 {
		ownerNow = in.Now.In(time.FixedZone("owner", *offset*60))
	}
	// A usage change held for midnight is waiting for the owner's new-day
	// snapshot. Publishing the previous day's stored projection *at* midnight
	// would create two GitHub commits when the client wakes and rolls its date.
	// Allow one scheduled retry for the new-day PUT. If it never arrives,
	// only maintenance may flush this exact intent, with its original date.
	if !ownerNow.IsZero() && in.Pending.Reason == ReasonCooldown &&
		validLocalDate(in.Candidate.AsOfDate) && earlierLocalDate(in.Candidate.AsOfDate, ownerNow.Format("2006-01-02")) {
		if !in.FromWorker || in.Pending.SnapshotID != in.Candidate.SnapshotID || in.Pending.DueAt.IsZero() || in.Now.Before(in.Pending.DueAt.Add(time.Hour)) {
			return PublicationDecision{Action: ActionNoChange, Reason: ReasonEarlierDate, Code: CodeSkippedDelta}
		}
	}
	minDelta := RefreshMinDeltaTokens
	switch {
	case *total >= 1_000_000_000 || *in.Verified.Total >= 1_000_000_000:
		minDelta = RefreshMinDeltaB
	case *total >= 1_000_000 || *in.Verified.Total >= 1_000_000:
		minDelta = RefreshMinDelta
	}
	if *total-*in.Verified.Total < minDelta {
		return PublicationDecision{Action: ActionNoChange, Reason: ReasonDelta, Code: CodeSkippedDelta}
	}
	if !ownerNow.IsZero() {
		y, m, d := ownerNow.Date()
		today := ownerNow.Format("2006-01-02")
		if in.Candidate.AsOfDate == today {
			wallMidnight := time.Date(y, m, d+1, 0, 0, 0, 0, ownerNow.Location())
			remaining := wallMidnight.Sub(ownerNow)
			if remaining > 0 && remaining <= RefreshMidnightMergeWindow {
				return PublicationDecision{Action: ActionWaitUntil, DueAt: wallMidnight, Reason: ReasonCooldown, Code: CodeWaitingCooldown}
			}
		}
	}
	return PublicationDecision{Action: ActionPublishNow, Reason: ReasonUsage, Code: CodePublished}
}

func dateRollover(v VerifiedWall, cand Snapshot) bool {
	return v.Proven && laterLocalDate(cand.AsOfDate, v.AsOfDate)
}

func retryable(in PublicationInput) bool {
	if !in.Pending.Failed || in.Pending.SnapshotID == "" {
		return false
	}
	if in.Verified.Proven && in.Candidate.SnapshotID != "" && in.Candidate.SnapshotID == in.Verified.SnapshotID {
		return false
	}
	return true
}

func tokenValue(s Snapshot) *int64 {
	return s.Periods.All.Totals.Total.Value
}

func validLocalDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func earlierLocalDate(next, prev string) bool {
	n, errN := time.Parse("2006-01-02", next)
	p, errP := time.Parse("2006-01-02", prev)
	if errN != nil || errP != nil {
		return false
	}
	return n.Before(p)
}

// VerifiedWallRegression reports why snap must not replace a proven wall.
// An earlier date is never a correction. A lower total is allowed only when
// permit is the exact audited drop. An empty result means the write may proceed.
func VerifiedWallRegression(wall VerifiedWall, snap Snapshot, permit Correction) string {
	if !wall.Proven {
		return ""
	}
	if validLocalDate(wall.AsOfDate) && validLocalDate(snap.AsOfDate) && earlierLocalDate(snap.AsOfDate, wall.AsOfDate) {
		return "verified snapshot is newer"
	}
	next := tokenValue(snap)
	if wall.Total != nil && (next == nil || *next < *wall.Total) {
		if next != nil && permit.Explains(*wall.Total, *next) {
			return ""
		}
		return "verified total is higher"
	}
	return ""
}

// WallFromSnapshot builds a verified wall when the snapshot id is the one
// that was published. The caller must already have proved that identity.
func WallFromSnapshot(s Snapshot, publishedAt time.Time) VerifiedWall {
	return VerifiedWall{
		Proven:      s.SnapshotID != "",
		SnapshotID:  s.SnapshotID,
		Total:       tokenValue(s),
		AsOfDate:    s.AsOfDate,
		PublishedAt: publishedAt,
	}
}
