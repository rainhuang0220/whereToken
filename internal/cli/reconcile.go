package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

const maxPlanBytes = (2 << 20) + 1024

func validPlanID(id string) bool { return syncagg.ValidReviewID(id) }

func parseReconcile(f *Flags, args []string) error {
	switch {
	case len(args) == 1 && args[0] == "--dry-run":
		f.Reconcile = "plan"
	case len(args) == 2 && (args[0] == "--apply" || args[0] == "--undo") && validPlanID(args[1]):
		f.Reconcile, f.PlanID = args[0][2:], args[1]
	default:
		return usageError{msg: "usage: wheretoken sync reconcile --dry-run | --apply PLAN_ID | --undo PLAN_ID"}
	}
	return nil
}

// The digest detects accidental edits and prevents sending the batch to
// another endpoint. The server separately authorizes and recomputes the plan.
type reviewedBatch struct {
	CursorHistory bool                      `json:"cursor_history,omitempty"`
	Withdraw      []syncagg.CodexWithdrawal `json:"withdraw,omitempty"`
	Codex         []syncagg.CodexProof      `json:"codex,omitempty"`
	Batch         syncagg.Batch             `json:"batch"`
	Digest        string                    `json:"digest"`
	ChangesHash   string                    `json:"changes_hash"`
}

func (a *App) reviewDigest(id string, b syncagg.Batch) string {
	hash := sha256.Sum256(mustJSON([]any{"review-v1", a.hostedBase(), id, b}))
	return hex.EncodeToString(hash[:])
}

func reviewPath(home adapter.Home, id string) string {
	return filepath.Join(filepath.Dir(community.ConfigPath(home)), "reconcile", id+".json")
}

func (a *App) saveReview(home adapter.Home, review syncagg.ReconcileResult, in syncagg.ReconcileRequest) error {
	b := in.Batch
	id := review.PlanID
	path := reviewPath(home, id)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("invalid review directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(reviewedBatch{CursorHistory: in.CursorHistory, Withdraw: in.Withdraw, Codex: in.Codex, Batch: b, Digest: a.reviewDigest(id, b), ChangesHash: review.ChangesHash()})
	if err != nil || len(raw) > maxPlanBytes {
		return errors.New("invalid review size")
	}
	f, err := os.CreateTemp(dir, ".review-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

var errStalePlan = errors.New("invalid, missing or stale plan. Run wheretoken sync reconcile --dry-run")

func (a *App) loadReview(home adapter.Home, id, device string) (syncagg.ReconcileRequest, error) {
	path := reviewPath(home, id)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPlanBytes || credstore.IsUnix() && info.Mode().Perm()&0077 != 0 {
		return syncagg.ReconcileRequest{}, errStalePlan
	}
	f, err := os.Open(path)
	if err != nil {
		return syncagg.ReconcileRequest{}, errStalePlan
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxPlanBytes+1))
	var saved reviewedBatch
	if err != nil || len(raw) > maxPlanBytes || json.Unmarshal(raw, &saved) != nil || !bytes.Equal(raw, mustJSON(saved)) || saved.Batch.DeviceID != device ||
		saved.Digest != a.reviewDigest(id, saved.Batch) || saved.Batch.Validate() != nil ||
		syncagg.ReviewPlanID(device, (syncagg.ReconcileRequest{CursorHistory: saved.CursorHistory, Batch: saved.Batch, Codex: saved.Codex, Withdraw: saved.Withdraw}).ReviewHash(), saved.ChangesHash) != id {
		return syncagg.ReconcileRequest{}, errStalePlan
	}
	return syncagg.ReconcileRequest{CursorHistory: saved.CursorHistory, Action: "apply", PlanID: id, Batch: saved.Batch, Codex: saved.Codex, Withdraw: saved.Withdraw}, nil
}

func (a *App) reconcile(flags Flags, home adapter.Home) error {
	pair, err := a.syncCreds(home)
	if err != nil {
		return err
	}
	in := syncagg.ReconcileRequest{Action: flags.Reconcile, PlanID: flags.PlanID}
	switch in.Action {
	case "plan":
		res := a.doScan(home, flags.Quiet, flags.Offline, flags.ASCII)
		if len(res.Errors) > 0 {
			return errors.New("incomplete scan. Run wheretoken doctor before reviewing history")
		}
		in.Batch, err = a.syncBatch(flags, res, pair)
	case "apply":
		in, err = a.loadReview(home, in.PlanID, pair.DeviceID)
		if in.CursorHistory {
			return errors.New("use wheretoken cursor sync --apply for this plan")
		}
	case "undo":
	default:
		return errStalePlan
	}
	if err != nil {
		return err
	}
	// A correction can be undone locally while a review file exists. Hold
	// the same lock as the ledger writer across the final check and upload.
	var active map[string]syncagg.CodexProof
	if in.Action == "plan" || len(in.Batch.CodexReceipts) > 0 || len(in.Codex) > 0 {
		unlock, ok, err := proclock.TryLock(a.scanLockPath(home))
		if err != nil || !ok {
			return errors.New("scan lock unavailable")
		}
		defer unlock()
		active, err = a.activeCodexProofs(home, in.Batch, true)
		if err != nil {
			return err
		}
		if in.Action == "plan" {
			in.Batch.CodexReceipts = activeReceipts(active)
			seen := map[syncagg.CodexWithdrawal]bool{}
			for _, id := range in.Batch.CodexReceipts {
				proof := active[id]
				if w := proof.Withdrawal(); w.Revision > 0 && !seen[w] {
					in.Withdraw = append(in.Withdraw, w)
					seen[w] = true
				}
			}
		} else if err := checkActiveCorrections(in, active); err != nil {
			return err
		}
	}
	result, err := a.requestReview(home, pair, in)
	if err != nil {
		return err
	}
	if in.Action == "plan" && result.Status == "blocked" && len(active) > 0 {
		key, err := base64.RawURLEncoding.DecodeString(pair.HMAC)
		if err != nil {
			return errCorrectionLedger
		}
		in.Codex = bindCodexChanges(result, active, key)
		if len(in.Codex) > 0 {
			result, err = a.requestReview(home, pair, in)
			if err != nil {
				return err
			}
		}
	}
	return a.reviewResult(home, in, result)
}

func (a *App) requestReview(home adapter.Home, pair credstore.Pairing, in syncagg.ReconcileRequest) (syncagg.ReconcileResult, error) {
	raw, err := json.Marshal(in)
	if err != nil || len(raw) > maxPlanBytes {
		return syncagg.ReconcileResult{}, errors.New("unable to encode review within service limit")
	}
	req, err := http.NewRequest(http.MethodPost, a.hostedBase()+"/api/v1/sync/reconcile", bytes.NewReader(raw))
	if err != nil {
		return syncagg.ReconcileResult{}, errors.New("invalid service URL")
	}
	req.Header.Set("Authorization", "Bearer "+pair.Token)
	binding, err := a.readUsageBinding(home, pair, a.hostedBase())
	if err != nil {
		return syncagg.ReconcileResult{}, err
	}
	if binding != "" {
		req.Header.Set("X-WhereToken-Usage-Source", binding)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.pairedDo(home, pair, a.doHTTP)(req)
	if err != nil {
		return syncagg.ReconcileResult{}, errors.New("history review could not be confirmed. Check the pairing and retry the same command")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return syncagg.ReconcileResult{}, errors.New("review requires the original paired ledger")
	case http.StatusConflict:
		return syncagg.ReconcileResult{}, errStalePlan
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return syncagg.ReconcileResult{}, errors.New("service does not support history review. Upgrade the service first")
	default:
		return syncagg.ReconcileResult{}, fmt.Errorf("history review failed: HTTP %d", resp.StatusCode)
	}
	const maxResponse = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	key, keyErr := base64.RawURLEncoding.DecodeString(pair.HMAC)
	var result syncagg.ReconcileResult
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err != nil || len(body) > maxResponse || dec.Decode(&result) != nil || dec.Decode(new(any)) != io.EOF || keyErr != nil || !result.Verify(in, pair.DeviceID, key) {
		return syncagg.ReconcileResult{}, errors.New("invalid history review response")
	}
	return result, nil
}

func (a *App) reviewResult(home adapter.Home, in syncagg.ReconcileRequest, r syncagg.ReconcileResult) error {
	switch r.Status {
	case "unchanged":
		fmt.Fprintln(a.Stdout, "No history changes needed for the submitted days.")
	case "blocked":
		a.printReview(r)
		return errors.New("insufficient evidence for migration. History preserved")
	case "ready":
		if err := a.saveReview(home, r, in); err != nil {
			return errors.New("could not save the review. History preserved")
		}
		a.printReview(r)
		fmt.Fprintf(a.Stdout, "To confirm these changes, run wheretoken sync reconcile --apply %s\n", r.PlanID)
	case "applied":
		fmt.Fprintf(a.Stdout, "Applied %s. Run wheretoken sync to upload new usage. To revert unchanged rows, run wheretoken sync reconcile --undo %s\n", r.PlanID, r.PlanID)
	case "reverted":
		fmt.Fprintf(a.Stdout, "Reverted %s\n", r.PlanID)
	default:
		return errors.New("unexpected history review response")
	}
	return nil
}

func (a *App) printReview(r syncagg.ReconcileResult) {
	fmt.Fprintln(a.Stdout, "Preview only. No hosted history changed.")
	for _, change := range r.Changes {
		fmt.Fprintf(a.Stdout, "%q %q %q\n", change.Date, change.Tool, change.Reason)
		for _, p := range change.Codex {
			if p.WithdrawRevision > 0 {
				fmt.Fprintf(a.Stdout, "  withdraw fully duplicated row %q/%q\n", p.Vendor, p.Model)
			}
			from := p.FromVersion
			if p.UsePrior {
				from = 1
			}
			fmt.Fprintf(a.Stdout, "  verified local revision %q v%d -> v%d\n", p.Reason, from, p.ToVersion)
		}
		for i, rows := range [][]syncagg.DailyModel{change.Before, change.After} {
			for _, row := range rows {
				fmt.Fprintf(a.Stdout, "  %s %q %q/%q miss=%d cache_read=%d cache_create=%d output=%d requests=%d turns=%d\n", []string{"before", "after"}[i], row.SourceScope, row.Vendor, row.Model, row.Miss, row.CacheRead, row.CacheCreate, row.Output, row.Requests, row.UserTurns)
			}
		}
	}
}
