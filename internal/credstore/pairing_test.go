package credstore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

var first = Pairing{Login: "first", DeviceID: "D1", HMAC: "K1", Token: "T1"}
var second = Pairing{Login: "second", DeviceID: "D2", HMAC: "K2", Token: "T2"}

func TestPairingInterruptedCommit(t *testing.T) {
	dir := os.Getenv("WT_PAIR_TEST_DIR")
	if dir != "" {
		s := DirStore(dir)
		p := NewPairings(&interrupted{s}, dir)
		_ = p.Replace(first, second)
		os.Exit(2)
	}
	dir = t.TempDir()
	p := NewPairings(DirStore(dir), dir)
	if err := p.Replace(Pairing{}, first); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestPairingInterruptedCommit$")
	cmd.Env = append(os.Environ(), "WT_PAIR_TEST_DIR="+dir)
	if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 27 {
		t.Fatalf("helper didn't exit at interrupted write: %v", err)
	}
	if got, err := p.Snapshot(); err != nil || got != first {
		t.Fatal("did not recover prior pairing")
	}
	if err := p.Replace(first, second); err != nil {
		t.Fatal(err)
	}
	if err := p.Replace(first, first); !errors.Is(err, ErrChanged) {
		t.Fatal("stale approval overwrote pairing")
	}
	if err := p.Clear(first); !errors.Is(err, ErrChanged) {
		t.Fatal("stale sign-out cleared replacement")
	}
	if got, err := p.Snapshot(); err != nil || got != second {
		t.Fatal("replacement not preserved")
	}
}

type interrupted struct{ Store }

func (s *interrupted) Set(k, v string) error {
	err := s.Store.Set(k, v)
	if err == nil && k == KeyDeviceID {
		os.Exit(27)
	}
	return err
}

func TestCompetingApprovals(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for range cap(results) {
		wg.Add(1)
		go func() { defer wg.Done(); results <- NewPairings(DirStore(dir), dir).Replace(Pairing{}, first) }()
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrChanged) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d commits", wins)
	}
}

func TestUnreadableRecoveryBlocksAllUse(t *testing.T) {
	dir := t.TempDir()
	s := DirStore(dir)
	p := NewPairings(s, dir)
	if err := p.Replace(Pairing{}, first); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pendingKey), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Snapshot(); err == nil {
		t.Fatal("corrupt transaction accepted")
	}
	if err := p.WithCurrent(first, func() error { t.Fatal("unverified credentials used"); return nil }); err == nil {
		t.Fatal("expected failure")
	}
}

func TestPairingNeverSplicesStorageBackends(t *testing.T) {
	a, b := DirStore(t.TempDir()), DirStore(t.TempDir())
	if err := a.Set(KeyDeviceToken, "one"); err != nil {
		t.Fatal(err)
	}
	if err := b.Set(KeyHMAC, "other"); err != nil {
		t.Fatal(err)
	}
	p := NewPairings(&chain{a, b}, t.TempDir())
	if got, err := p.Snapshot(); err == nil && got.HMAC != "" && got.Token != "" {
		t.Fatal("spliced credentials")
	}
}

func TestPrimaryIgnoresStaleFileTransaction(t *testing.T) {
	primary, legacy := DirStore(t.TempDir()), DirStore(t.TempDir())
	p := NewPairings(&chain{primary, legacy}, t.TempDir())
	if err := p.Replace(Pairing{}, first); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Set(pendingKey, journal(second)); err != nil {
		t.Fatal(err)
	}
	got, err := p.Snapshot()
	if err != nil || got != first {
		t.Fatal("legacy undo record changed the active pairing")
	}
}

type lostDeleteReply struct{ Store }

func (s lostDeleteReply) Delete(k string) error {
	err := s.Store.Delete(k)
	if k == pendingKey && err == nil {
		return errors.New("reply lost")
	}
	return err
}

func TestCommitPointIsVerifiedAfterLostDeleteReply(t *testing.T) {
	dir := t.TempDir()
	p := NewPairings(lostDeleteReply{DirStore(dir)}, dir)
	if err := p.Replace(Pairing{}, first); err != nil {
		t.Fatal("reported failure despite confirmed commit")
	}
	if got, err := p.Snapshot(); err != nil || got != first {
		t.Fatal("committed tuple lost")
	}
}

func TestSecurityWriteNeverExposesValueInArgv(t *testing.T) {
	args := []string{"add-generic-password", "-U", "-s", keychainService, "-a", "hosted.device-token", "-w", "wtd_1.secret"}
	argv, stdin, err := securityInvocation(args)
	if err != nil || len(argv) != 1 || argv[0] != "-i" || stdin != "add-generic-password -U -s whereToken -a hosted.device-token -w wtd_1.secret\n" {
		t.Fatal("unsafe security invocation")
	}
	for _, bad := range []string{"\nextra", "mixed words", "a\x00b", `"quoted"`, "bad\\escape", ""} {
		args[len(args)-1] = bad
		if _, _, err := securityInvocation(args); err == nil {
			t.Fatal("accepted unsafe interactive argument")
		}
	}
}

func TestZeroLengthJournalCannotAuthorizeUpload(t *testing.T) {
	dir := t.TempDir()
	p := NewPairings(DirStore(dir), dir)
	if err := p.Replace(Pairing{}, first); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, pendingKey), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Snapshot(); err == nil {
		t.Fatal("empty undo record treated as absent")
	}
}

func TestReplaceWithRunsOnlyWinningEnrollment(t *testing.T) {
	dir := t.TempDir()
	p := NewPairings(DirStore(dir), dir)
	var enrolled int
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range cap(results) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- p.ReplaceWith(Pairing{}, func() (Pairing, error) {
				enrolled++
				if _, err := p.TrySnapshot(); err == nil {
					t.Error("credential lock not held during enrollment")
				}
				return first, nil
			})
		}()
	}
	wg.Wait()
	close(results)
	var wins int
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrChanged) {
			t.Fatal(err)
		}
	}
	if wins != 1 || enrolled != 1 {
		t.Fatalf("wins=%d enroll=%d", wins, enrolled)
	}
}

func TestReplaceWithRejectsLateExternalChangeAndPreparationErrors(t *testing.T) {
	dir := t.TempDir()
	store := DirStore(dir)
	p := NewPairings(store, dir)
	if err := p.Replace(Pairing{}, first); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("enrollment failed")
	if err := p.ReplaceWith(first, func() (Pairing, error) { return second, failed }); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if got, err := p.Snapshot(); err != nil || got != first {
		t.Fatal("unsuccessful enrollment replaced the old tuple")
	}
	err := p.ReplaceWith(first, func() (Pairing, error) { return second, store.Set(KeyDeviceToken, "externally-changed") })
	if !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if got, err := p.Snapshot(); err != nil || got.Token != "externally-changed" || got.DeviceID != first.DeviceID {
		t.Fatal("external edit overwritten")
	}
}
