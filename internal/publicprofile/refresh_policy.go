package publicprofile

import "time"

const (
	// Dynamic unit threshold: below 1M, the unit is one token (0.01
	// token rounds up to the smallest measurable integer, one token); from
	// 1M to below 1B, 0.01M; from 1B onward, 0.01B. These are raw deltas,
	// not differences of rounded numbers displayed on the activity wall.
	RefreshMinDeltaTokens int64 = 1
	RefreshMinDelta       int64 = 10_000
	RefreshMinDeltaB      int64 = 10_000_000
	// In the four hours before the owner's local midnight, postpone usage
	// publication to that daily rollover. Never postpone a new local date.
	RefreshMidnightMergeWindow = 4 * time.Hour
	// Kept for compatibility with earlier policy tests/clients. The new
	// growth gate no longer adds a separate one-hour cooldown.
	RefreshCooldown = time.Hour
)

const (
	PhaseIdle      = "idle"
	PhasePublished = "published"
	PhaseSkipped   = "skipped"
	PhaseWaiting   = "waiting"
)

const (
	CodePublished         = "PUBLISHED"
	CodeDateRollover      = "DATE_ROLLOVER"
	CodeSkippedCooldown   = "SKIPPED_COOLDOWN"
	CodeSkippedDelta      = "SKIPPED_DELTA"
	CodeWillRetry         = "WILL_RETRY"
	CodeNotSignedIn       = "NOT_SIGNED_IN"
	CodeOffline           = "OFFLINE"
	CodeBusy              = "BUSY"
	CodeWaitingCooldown   = "WAITING_COOLDOWN"
	CodePendingGitHub     = "PENDING_GITHUB"
	CodeBlockedData       = "BLOCKED_DATA"
	CodeBlockedAuth       = "BLOCKED_AUTH"
	CodeBlockedRegression = "BLOCKED_REGRESSION"
	CodeVerified          = "VERIFIED"
)

// Decision is the client upload gate. Publish is true when a sanitized PUT
// should be attempted. It is not a claim that GitHub has verified the wall.
// Action is the shared publication result. Labels are fixed phase text.
type Decision struct {
	Publish bool
	Phase   string
	Label   string
	Code    string
	Action  string
	DueAt   time.Time
	// Detail is a comma-separated list of catalog agent ids. It is empty
	// unless a coverage block can name them. It is not a path or an error.
	Detail string
}

// RefreshInput is the client view of the shared wall gate. Remote is the
// accepted hosted snapshot. Verified is the GitHub wall. When WallKnown is
// false, an old envelope has no wall object: the accepted snapshot is the
// only watermark the client can see, and the hosted process remains the
// authority once it sends wall. Totals are integer pointers. Nil is
// unavailable and is never treated as zero.
type RefreshInput struct {
	Local           Snapshot
	Remote          *Snapshot
	RemoteUpdatedAt time.Time
	Verified        VerifiedWall
	Pending         PendingIntent
	WallKnown       bool
	Now             time.Time
	Offline         bool
	Correction      Correction
}

// DecideRefresh chooses whether the client should PUT a sanitized snapshot.
// GitHub publication is DecidePublication. Qualifying growth that occurs
// within four owner-local hours before midnight is uploaded once and the
// hosted wall waits for the date rollover. A later date does not wait.
func DecideRefresh(in RefreshInput) Decision {
	if in.Offline {
		if in.Remote != nil && in.Remote.SnapshotID != "" {
			return skipped("离线不覆盖已发布快照", CodeOffline)
		}
		return skipped("离线不发布", CodeOffline)
	}
	verified := in.Verified
	if !in.WallKnown && in.Remote != nil && in.Remote.SnapshotID != "" {
		verified = WallFromSnapshot(*in.Remote, in.RemoteUpdatedAt)
		verified.LitDays = EncodeLitDays(*in.Remote)
	} else if verified.LitDays == "" && in.Remote != nil && verified.Proven && verified.SnapshotID != "" && in.Remote.SnapshotID == verified.SnapshotID {
		verified.LitDays = EncodeLitDays(*in.Remote)
	}
	pub := DecidePublication(PublicationInput{
		Candidate:  in.Local,
		Accepted:   in.Remote,
		Verified:   verified,
		Pending:    in.Pending,
		Now:        in.Now,
		Offline:    false,
		Correction: in.Correction,
	})
	// The hosted projection may be ahead of the verified wall. Guard the
	// upload against either high-water mark, but keep visible increments
	// relative to the wall and retain more specific collection failures.
	if in.Remote != nil && in.Remote.SnapshotID != "" && pub.Reason != ReasonUnavailable && pub.Reason != ReasonCoverage {
		local, accepted := tokenValue(in.Local), tokenValue(*in.Remote)
		if local != nil && accepted != nil && *local < *accepted {
			pub = PublicationDecision{Action: ActionBlocked, Reason: ReasonNegative, Code: CodeBlockedRegression}
		}
	}
	return refreshFromPublication(pub, in)
}

func refreshFromPublication(pub PublicationDecision, in RefreshInput) Decision {
	switch pub.Action {
	case ActionPublishNow:
		if pub.Reason == ReasonDate {
			return Decision{Publish: true, Phase: PhasePublished, Label: "日期已更新", Code: CodeDateRollover, Action: pub.Action}
		}
		if pub.Reason == ReasonActivity {
			return Decision{Publish: true, Phase: PhasePublished, Label: "活动已更新", Code: CodePublished, Action: pub.Action}
		}
		d := publishedUsage()
		d.Action = pub.Action
		return d
	case ActionWaitUntil:
		already := in.Remote != nil && in.Remote.SnapshotID != "" && in.Remote.SnapshotID == in.Local.SnapshotID
		return Decision{
			Publish: !already,
			Phase:   PhaseWaiting,
			Label:   "接近零点，合并更新",
			Code:    CodeWaitingCooldown,
			Action:  pub.Action,
			DueAt:   pub.DueAt,
		}
	case ActionRetryPending:
		return Decision{Publish: false, Phase: PhaseWaiting, Label: "主页更新将重试", Code: CodePendingGitHub, Action: pub.Action}
	case ActionBlocked:
		d := blockedDecision(pub, in)
		d.Detail = pub.Detail
		return d
	default:
		return noChangeDecision(pub, in)
	}
}

func blockedDecision(pub PublicationDecision, in RefreshInput) Decision {
	switch pub.Reason {
	case ReasonUnavailable:
		if in.Remote != nil && in.Remote.SnapshotID != "" {
			return skipped("用量不可用，保留上次", CodeBlockedData)
		}
		return skipped("用量不可用", CodeBlockedData)
	case ReasonCoverage:
		return skipped("覆盖变弱，保留上次", CodeBlockedData)
	case ReasonNegative:
		return skipped("用量回退，保留上次", CodeBlockedRegression)
	case ReasonUnknownVerified:
		return skipped("已发布用量未知，保留上次", CodeBlockedData)
	case ReasonCooldown:
		return skipped("间隔未满 1 小时", CodeSkippedCooldown)
	default:
		return skipped("用量不可用，保留上次", CodeBlockedData)
	}
}

func noChangeDecision(pub PublicationDecision, in RefreshInput) Decision {
	switch pub.Reason {
	case ReasonEarlierDate:
		return skipped("日期早于已发布", CodeSkippedDelta)
	case ReasonSame:
		return skipped("快照未变", CodeSkippedDelta)
	case ReasonDelta:
		return skipped("增量未到可见刻度", CodeSkippedDelta)
	default:
		if in.Remote != nil {
			return skipped("增量未到可见刻度", CodeSkippedDelta)
		}
		return skipped("用量不可用", "")
	}
}

// AllowedRefreshCode is the only set persisted in profile-refresh-state.json.
func AllowedRefreshCode(code string) bool {
	switch code {
	case "", CodePublished, CodeDateRollover, CodeSkippedCooldown, CodeSkippedDelta, CodeWillRetry, CodeNotSignedIn, CodeOffline, CodeBusy, CodeWaitingCooldown, CodePendingGitHub, CodeBlockedData, CodeBlockedAuth, CodeBlockedRegression, CodeVerified:
		return true
	default:
		return false
	}
}

func publishedUsage() Decision {
	return Decision{Publish: true, Phase: PhasePublished, Label: "用量已更新", Code: CodePublished}
}

func skipped(label, code string) Decision {
	return Decision{Phase: PhaseSkipped, Label: label, Code: code}
}

// FailedRefresh is the fixed failure phase. The caller retries a transport
// error on a later invocation and does not loop a rejected body.
func FailedRefresh() Decision {
	return Decision{Phase: PhaseFailed, Label: "更新失败，下次再试", Code: CodeWillRetry}
}
