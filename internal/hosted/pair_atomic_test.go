package hosted

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type pairFixture struct {
	store        *Store
	auth         authCookies
	user         User
	code, secret string
	now          time.Time
}

func newPairFixture(t *testing.T) pairFixture {
	t.Helper()
	st := readyStore(t)
	u, err := st.UpsertGitHubUser(t.Context(), GitHubIdentity{ID: uniqueGitHubID(t), Login: uniqueID(t)})
	if err != nil {
		t.Fatal(err)
	}
	raw, sess, err := st.CreateSession(t.Context(), u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	auth := authCookies{&http.Cookie{Name: cookieSession, Value: raw}, &http.Cookie{Name: cookieCSRF, Value: sess.CSRFToken}}
	code, err := st.newDisplayCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	secret, hash, err := newOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	now := st.clock().Truncate(time.Second)
	if err := st.CreatePairChallenge(t.Context(), code, hash, DeviceMeta{Label: "paired-test"}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	return pairFixture{st, auth, u, code, secret, now}
}

type pairReply struct {
	Status   string `json:"status"`
	Token    string `json:"device_token"`
	Device   string `json:"device_id"`
	Version  int    `json:"usage_binding_version"`
	httpCode int
}

func (f pairFixture) request(action string, accept bool) pairReply {
	// A different handler per request models independent API instances.
	h := NewMux(MuxOptions{Store: f.store, Now: func() time.Time { return f.now }})
	body, _ := json.Marshal(map[string]any{"display_code": f.code, "device_secret": f.secret, "accept": accept})
	r := httptest.NewRequest("POST", "/api/v1/pair/"+action, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if action == "confirm" {
		f.auth.apply(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	reply := pairReply{httpCode: w.Code}
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	return reply
}

func (f pairFixture) devices(t *testing.T, want int) {
	t.Helper()
	var n int
	if err := f.store.db.QueryRow("SELECT COUNT(*) FROM devices WHERE user_id=?", f.user.ID).Scan(&n); err != nil || n != want {
		t.Fatalf("registered devices=%d want %d (%v)", n, want, err)
	}
}

func TestPairConcurrentDecisionsAndDelivery(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		f := newPairFixture(t)
		const n = 8
		start := make(chan struct{})
		results := make(chan pairReply, n)
		for i := range n {
			go func() { <-start; results <- f.request("confirm", !mixed || i%2 == 0) }()
		}
		close(start)
		wins := 0
		var approved string
		for range n {
			r := <-results
			switch r.httpCode {
			case 200:
				wins++
				approved = r.Device
			case 410:
			default:
				t.Errorf("unexpected decision response %d", r.httpCode)
			}
			if r.Token != "" {
				t.Error("browser received a credential")
			}
		}
		if wins != 1 {
			t.Fatalf("committed decisions %d", wins)
		}
		f.devices(t, 0)
		if approved == "" {
			if !mixed || f.request("status", false).Status != "denied" {
				t.Fatal("wrong decision")
			}
			continue
		}
		for range n {
			go func() { results <- f.request("status", false) }()
		}
		delivered := 0
		for range n {
			r := <-results
			switch r.Status {
			case "approved":
				delivered++
				if r.Device != approved || r.Version != 1 || r.Token == "" {
					t.Fatal("mismatched approval")
				}
				dev, user, err := f.store.DeviceByToken(t.Context(), r.Token)
				if err != nil || user.ID != f.user.ID || dev.PublicID != approved {
					t.Fatal("invalid delivered credential")
				}
			case "consumed":
				if r.Token != "" {
					t.Fatal("token replayed")
				}
			default:
				t.Fatalf("unexpected exchange %d", r.httpCode)
			}
		}
		if delivered != 1 {
			t.Fatalf("delivered %d times", delivered)
		}
		f.devices(t, 1)
	}
}

func TestPairRejectedDecisionsAndExpiredDelivery(t *testing.T) {
	f := newPairFixture(t)
	if f.request("confirm", true).httpCode != 200 {
		t.Fatal("approval failed")
	}
	if f.store.ConsumePair(t.Context(), f.code, f.user.ID) == nil || f.store.DenyPair(t.Context(), f.code, f.user.ID) == nil {
		t.Fatal("zero-row update accepted")
	}
	f.now = f.now.Add(time.Minute)
	if f.request("status", false).Status != "expired" {
		t.Fatal("expired token released")
	}
	f.devices(t, 0)
}

func TestPairChecksOwnerSessionAndLegacyConsumption(t *testing.T) {
	f := newPairFixture(t)
	legacy := newPairFixture(t)
	if err := legacy.store.ConsumePair(t.Context(), legacy.code, legacy.user.ID); err != nil {
		t.Fatal(err)
	}
	if r := legacy.request("status", false); r.Status != "consumed" || r.Token != "" {
		t.Fatal("reissued an old approval")
	}
	legacy.devices(t, 0)
	sess, err := f.store.LookupSession(t.Context(), f.auth.Session.Value)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteSession(t.Context(), f.auth.Session.Value); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.decidePair(t.Context(), f.code, f.user.ID, &sess, true, f.store.clock); err != ErrUnauthorized {
		t.Fatal("accepted a stale session")
	}
	if r := f.request("status", false); r.Status != "pending" {
		t.Fatal("failed approval spent challenge")
	}
	f.auth = legacy.auth
	if r := f.request("confirm", true); r.httpCode != 200 {
		t.Fatal("approval failed")
	}
	fake := f
	fake.secret = "wrong"
	if r := fake.request("status", false); r.httpCode != 401 || r.Token != "" {
		t.Fatal("unverified exchange")
	}
	if _, err := f.store.db.Exec("UPDATE pairing_challenges SET user_id=? WHERE display_code=?", f.user.ID, f.code); err != nil {
		t.Fatal(err)
	}
	if r := f.request("status", false); r.httpCode != 401 || r.Token != "" {
		t.Fatal("approval moved between accounts")
	}
	f.devices(t, 0)
	legacy.devices(t, 0)
}

func TestPairExpiryDuringExchangeRollsBackDevice(t *testing.T) {
	f := newPairFixture(t)
	if f.request("confirm", true).httpCode != 200 {
		t.Fatal("approval failed")
	}
	ticks := 0
	status, v, err := f.store.pollPair(t.Context(), f.code, f.secret, func() time.Time {
		ticks++
		if ticks >= 3 {
			return f.now.Add(time.Minute)
		}
		return f.now
	})
	if err != nil || status != "expired" || v.rawToken != "" {
		t.Fatal("expired exchange leaked a credential")
	}
	f.devices(t, 0)
}

func TestPairConcurrentAccountsOnlyWinnerCanIssue(t *testing.T) {
	a, b := newPairFixture(t), newPairFixture(t)
	b.code, b.secret = a.code, a.secret
	start := make(chan struct{})
	type decision struct {
		f    pairFixture
		code int
	}
	res := make(chan decision, 2)
	for _, f := range []pairFixture{a, b} {
		go func() { <-start; res <- decision{f, f.request("confirm", true).httpCode} }()
	}
	close(start)
	first, second := <-res, <-res
	if first.code != 200 {
		first, second = second, first
	}
	if first.code != 200 || second.code != 410 {
		t.Fatalf("unexpected decisions %d / %d", first.code, second.code)
	}
	reply := a.request("status", false)
	_, user, err := a.store.DeviceByToken(t.Context(), reply.Token)
	if err != nil || reply.Status != "approved" || user.ID != first.f.user.ID {
		t.Fatal("delivered to wrong account")
	}
	first.f.devices(t, 1)
	second.f.devices(t, 0)
}
