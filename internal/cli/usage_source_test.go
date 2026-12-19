package cli

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter/testhome"
	"github.com/rainhuang0220/whereToken/internal/credstore"
)

const (
	previousSource = "00000000-0000-4000-8000-000000000001"
	approvedDevice = "00000000-0000-4000-8000-000000000002"
)

func sourceLogin(t *testing.T, credentials map[string]string, modern bool, flags ...string) (*App, *memCreds, *strings.Builder) {
	t.Helper()
	a, _, _ := testApp(append([]string{"login", "--no-sync"}, flags...))
	a.Home = testhome.New(t.TempDir())
	cs := &memCreds{m: credentials}
	a.Creds = cs
	a.OpenURL = func(string) error { return nil }
	a.Sleep = func(time.Duration) {}
	log := new(strings.Builder)
	a.Stderr = log
	a.HTTPDo = func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/pair/start":
			return jsonRes(200, map[string]string{"display_code": "test", "device_secret": "fixture", "verification_url": "https://example.test/pair"})
		case "/api/v1/pair/status":
			data := map[string]any{"status": "approved", "device_token": "approved-token", "user_login": "prior", "device_id": approvedDevice, "source_hmac_key": priorPairing()[credstore.KeyHMAC]}
			if modern {
				data["usage_binding_version"] = 1
			}
			return jsonRes(200, data)
		case "/api/v1/devices/self/revoke":
			return jsonRes(204, nil)
		default:
			t.Fatalf("unexpected request: %s", req.URL.Path)
		}
		return nil, nil
	}
	return a, cs, log
}

func TestSourceEnrollmentAndReplaceSharePairingLock(t *testing.T) {
	prior := priorPairing()
	prior[credstore.KeyDeviceID] = previousSource
	a, cs, log := sourceLogin(t, prior, true)
	do := a.HTTPDo
	var auth []string
	var binding string
	a.HTTPDo = func(req *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(req.URL.Path, "/usage-source") {
			return do(req)
		}
		if _, err := a.pairings(a.Home).TrySnapshot(); err == nil {
			t.Error("enrollment ran outside credential lock")
		}
		var body struct{ Binding, Choice string }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Choice != "" || len(body.Binding) != 64 || binding != "" && body.Binding != binding {
			t.Fatal("invalid binding")
		}
		binding = body.Binding
		auth = append(auth, req.Header.Get("Authorization"))
		return jsonRes(200, map[string]string{"device_id": previousSource})
	}
	if code := a.Run(); code != ExitOK || cs.m[credstore.KeyDeviceToken] != "approved-token" || cs.m[credstore.KeyDeviceID] != previousSource || len(auth) != 2 || auth[0] != "Bearer prior-token" || auth[1] != "Bearer approved-token" {
		t.Fatalf("exit=%d err=%s", code, log)
	}
}

func TestStaleSourceApprovalCannotEnrollOrReplace(t *testing.T) {
	for _, choice := range [][]string{{}, {"--new-source"}, {"--resume-source", previousSource}} {
		a, cs, _ := sourceLogin(t, map[string]string{}, true, choice...)
		do := a.HTTPDo
		winner := priorPairing()
		enrolled, revoked := false, false
		a.HTTPDo = func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/v1/pair/status":
				cs.m = maps.Clone(winner)
			case "/api/v1/devices/self/usage-source":
				enrolled = true
				return jsonRes(200, map[string]string{"device_id": approvedDevice})
			case "/api/v1/devices/self/revoke":
				revoked = r.Header.Get("Authorization") == "Bearer approved-token"
			}
			return do(r)
		}
		if code := a.Run(); code != ExitFail || enrolled || !revoked || !maps.Equal(cs.m, winner) {
			t.Errorf("stale request made enrollment=%v cleanup=%v", enrolled, revoked)
		}
	}
}

func TestLegacyLoginCannotDuplicateExistingSource(t *testing.T) {
	for _, mode := range []string{"prior", "nonce"} {
		t.Run(mode, func(t *testing.T) {
			before := map[string]string{}
			if mode == "prior" {
				before = priorPairing()
			}
			a, cs, log := sourceLogin(t, maps.Clone(before), false)
			if mode == "nonce" {
				if _, err := a.usageBinding(a.Home, credstore.Pairing{HMAC: priorPairing()[credstore.KeyHMAC]}, a.hostedBase()); err != nil {
					t.Fatal(err)
				}
			}
			if code := a.Run(); code != ExitFail || !strings.Contains(log.String(), "Upgrade Hosted") || !maps.Equal(cs.m, before) {
				t.Fatalf("legacy server accepted a second source: exit=%d", code)
			}
		})
	}
}

func TestExplicitSourceLeavesPriorDeviceUnchanged(t *testing.T) {
	for _, choice := range []string{"new", "00000000-0000-4000-8000-000000000003"} {
		args := []string{"--resume-source", choice}
		expected := choice
		if choice == "new" {
			args = []string{"--new-source"}
			expected = approvedDevice
		}
		a, cs, log := sourceLogin(t, priorPairing(), true, args...)
		do := a.HTTPDo
		calls := 0
		a.HTTPDo = func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/usage-source") {
				calls++
				var in struct{ Choice string }
				if json.NewDecoder(r.Body).Decode(&in) != nil || in.Choice != choice || r.Header.Get("Authorization") != "Bearer approved-token" {
					t.Error("wrong choice or credential")
				}
				return jsonRes(200, map[string]string{"device_id": expected})
			}
			return do(r)
		}
		if code := a.Run(); code != ExitOK || calls != 1 || cs.m[credstore.KeyDeviceID] != expected {
			t.Fatal(code, calls, log)
		}
	}
}

func TestSourceUpgradeRequiresSameEnrolledIdentity(t *testing.T) {
	before := priorPairing()
	before[credstore.KeyDeviceID] = previousSource
	a, cs, _ := sourceLogin(t, maps.Clone(before), true)
	do := a.HTTPDo
	cleanup := false
	a.HTTPDo = func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/devices/self/usage-source":
			id := approvedDevice
			if r.Header.Get("Authorization") == "Bearer prior-token" {
				id = previousSource
			}
			return jsonRes(200, map[string]string{"device_id": id})
		case "/api/v1/devices/self/revoke":
			cleanup = r.Header.Get("Authorization") == "Bearer approved-token"
		}
		return do(r)
	}
	if code := a.Run(); code != ExitFail || !cleanup || !maps.Equal(cs.m, before) {
		t.Fatal("inconsistent source silently replaced prior credentials")
	}
}

func TestSourceEnrollmentFailureOnlyRevokesUnusedApproval(t *testing.T) {
	for _, mode := range []string{"committed", "unreadable", "rolled-back"} {
		t.Run(mode, func(t *testing.T) {
			before := priorPairing()
			a, cs, log := sourceLogin(t, maps.Clone(before), true, "--new-source")
			store := &faultPairing{memCreds: *cs}
			a.Creds = store
			do := a.HTTPDo
			var revoked bool
			a.HTTPDo = func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/devices/self/usage-source":
					switch mode {
					case "committed":
						store.m[credstore.KeyDeviceToken] = "approved-token"
					case "unreadable":
						store.failRead = credstore.KeyDeviceToken
					case "rolled-back":
						store.failSet = credstore.KeyDeviceToken
					}
					return jsonRes(200, map[string]string{"device_id": approvedDevice})
				case "/api/v1/devices/self/revoke":
					revoked = true
					if r.Header.Get("Authorization") != "Bearer approved-token" {
						t.Fatal("revoked the original token")
					}
				}
				return do(r)
			}
			if code := a.Run(); code != ExitFail || revoked != (mode == "rolled-back") {
				t.Fatalf("exit=%d revoked=%v err=%s", code, revoked, log)
			}
			if mode == "rolled-back" && !maps.Equal(before, store.m) {
				t.Fatal("did not restore previous credentials")
			}
		})
	}
}
