package hosted

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// The device lookup and revocation statements use portable SQL. Exercise
// them without a configured service, network listener or production token.
func revokeFixture(t *testing.T) (*Store, http.Handler) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`
		CREATE TABLE users (id INTEGER PRIMARY KEY, public_id TEXT, github_id INTEGER, github_login TEXT, avatar_url TEXT, profile_seed TEXT, source_hmac_key BLOB, deleted_at DATETIME);
		CREATE TABLE devices (id INTEGER PRIMARY KEY, user_id INTEGER, public_id TEXT UNIQUE, label TEXT, os TEXT, arch TEXT, client_version TEXT, token_hash BLOB UNIQUE, last_seen_at DATETIME, revoked_at DATETIME);
		INSERT INTO users VALUES(1,'user',1,'user','','seed',X'01',NULL);
		INSERT INTO devices VALUES(1,1,'device','label','os','arch','test',?,NULL,NULL)`, hashBytes([]byte("fixture"))); err != nil {
		t.Fatal(err)
	}
	store := &Store{db: db}
	return store, NewMux(MuxOptions{Store: store})
}

func revokeRequest(handler http.Handler, token string) int {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/devices/self/revoke", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w.Code
}

func TestRevokeSelfSeparatesInvalidTokensFromStoreFailure(t *testing.T) {
	for _, tc := range []struct {
		name, setup, token string
		status             int
	}{
		{"missing", "", "", 401},
		{"unknown", "", "absent", 401},
		{"deleted owner", "UPDATE users SET deleted_at=CURRENT_TIMESTAMP", "fixture", 401},
		{"revoked", "UPDATE devices SET revoked_at=CURRENT_TIMESTAMP", "fixture", 401},
		{"device lookup", "DROP TABLE devices", "fixture", 503},
		{"owner lookup", "DROP TABLE users", "fixture", 503},
		{"write", `CREATE TRIGGER reject_revoke BEFORE UPDATE OF revoked_at ON devices BEGIN SELECT RAISE(ABORT,'unavailable'); END`, "fixture", 500},
		{"active", "", "fixture", 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, h := revokeFixture(t)
			if tc.setup != "" {
				if _, err := st.db.Exec(tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			if got := revokeRequest(h, tc.token); got != tc.status {
				t.Fatalf("got %d want %d", got, tc.status)
			}
			if tc.status == 204 {
				if got := revokeRequest(h, tc.token); got != 401 {
					t.Fatalf("revoked bearer still accepted: %d", got)
				}
			}
		})
	}
}

func TestRevokeDeviceConcurrentWritersPreserveFirstRevocation(t *testing.T) {
	st, _ := revokeFixture(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- st.RevokeDevice(t.Context(), 1, "device")
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	var first, second time.Time
	read := func(dest *time.Time) {
		if err := st.db.QueryRow("SELECT revoked_at FROM devices WHERE id=1").Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	read(&first)
	st.now = func() time.Time { return first.Add(time.Hour) }
	if err := st.RevokeDevice(t.Context(), 1, "device"); err != nil {
		t.Fatal(err)
	}
	read(&second)
	if first.IsZero() || !second.Equal(first) {
		t.Fatal("revocation time changed")
	}
	if err := st.RevokeDevice(t.Context(), 2, "device"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("different owner: %v", err)
	}
}

func TestRevokeSelfNoStore(t *testing.T) {
	if got := revokeRequest(NewMux(MuxOptions{}), "fixture"); got != http.StatusServiceUnavailable {
		t.Fatalf("missing store returned %d", got)
	}
}

func TestRevokeSelfTwoRequestsAlreadyAuthenticated(t *testing.T) {
	st, h := revokeFixture(t)
	// Pause at the first timestamp after authentication until the second
	// lookup has returned the same live device.
	var calls atomic.Int32
	both := make(chan struct{})
	st.now = func() time.Time {
		if calls.Add(1) == 2 {
			close(both)
		}
		select {
		case <-both:
		case <-time.After(5 * time.Second):
			t.Error("second request did not reach the revocation race")
		}
		return time.Now()
	}
	codes := make(chan int, 2)
	for range 2 {
		go func() { codes <- revokeRequest(h, "fixture") }()
	}
	for range 2 {
		if got := <-codes; got != http.StatusNoContent {
			t.Errorf("already authenticated request got %d", got)
		}
	}
}
