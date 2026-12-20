package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/community"
	"github.com/rainhuang0220/whereToken/internal/credstore"
)

func (a *App) hostedBase() string {
	if a.LookupEnv != nil {
		if v := strings.TrimSpace(a.LookupEnv("WHERETOKEN_HOSTED_URL")); v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return HostedWebURL
}

func validHostedBase(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(base, "#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || strings.EqualFold(u.Hostname(), "localhost"))
}

func serviceID(base string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(base))) }

func checkPairingService(pair credstore.Pairing, base string) error {
	// Legacy pairings predate endpoint binding. A custom service requires
	// a fresh login before receiving historical usage.
	if validHostedBase(base) && (pair.Service == serviceID(base) || pair.Service == "" && base == HostedWebURL) {
		return nil
	}
	return errors.New("hosted service differs from the pairing. Verify WHERETOKEN_HOSTED_URL and run wheretoken login")
}

func stopHostedRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (a *App) credStore(home adapter.Home) credstore.Store {
	if a.Creds != nil {
		return a.Creds
	}
	return credstore.Open(filepath.Dir(community.ConfigPath(home)))
}

func (a *App) pairings(home adapter.Home) credstore.Pairings {
	return credstore.NewPairings(a.credStore(home), filepath.Dir(community.ConfigPath(home)))
}

func (a *App) pairedDo(home adapter.Home, pairing credstore.Pairing, do func(*http.Request) (*http.Response, error)) func(*http.Request) (*http.Response, error) {
	return func(req *http.Request) (*http.Response, error) {
		base := a.hostedBase()
		if err := checkPairingService(pairing, base); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(req.URL.String(), base+"/api/v1/") {
			return nil, credstore.ErrChanged
		}
		var resp *http.Response
		err := a.pairings(home).WithCurrent(pairing, func() error {
			if pairing.Token == "" || req.Header.Get("Authorization") != "Bearer "+pairing.Token {
				return credstore.ErrChanged
			}
			if err := req.Context().Err(); err != nil {
				return err
			}
			var err error
			resp, err = do(req)
			return err
		})
		return resp, err
	}
}

func (a *App) runLogin(flags Flags, home adapter.Home) int {
	pairings := a.pairings(home)
	prior, err := pairings.Snapshot()
	if err != nil {
		fmt.Fprintln(a.Stderr, "could not read existing local credentials.")
		return ExitFail
	}
	base := a.hostedBase()
	if !validHostedBase(base) {
		fmt.Fprintln(a.Stderr, "pairing requires HTTPS or a loopback server")
		return ExitFail
	}
	label := defaultDeviceLabel(a.GOOS, a.GOARCH)
	body, _ := json.Marshal(map[string]string{
		"os":             a.GOOS,
		"arch":           a.GOARCH,
		"client_version": a.Version,
		"label":          label,
	})
	res, err := a.jsonRequest(http.MethodPost, base+"/api/v1/pair/start", body, "")
	if err != nil {
		fmt.Fprintln(a.Stderr, "pair start failed")
		return ExitFail
	}
	code, _ := res["display_code"].(string)
	secret, _ := res["device_secret"].(string)
	verify, _ := res["verification_url"].(string)
	if code == "" || secret == "" || verify == "" {
		fmt.Fprintln(a.Stderr, "pair start failed")
		return ExitFail
	}
	// The approval covers only this login. A stored pairing, a manual sync
	// or an upgrade must never create an automatic sync grant.
	requestAuto := !flags.NoSync && !a.wantOffline(flags) && !a.alternateUsage(flags)
	if requestAuto {
		fmt.Fprintln(a.Stdout, "Approving connects this device and syncs aggregated usage and a sanitized public profile snapshot.")
		fmt.Fprintln(a.Stdout, "After the first successful sync, supported installations add a per-user task that runs every 30 minutes. It compares private totals as needed and applies verified repairs.")
		fmt.Fprintln(a.Stdout, "The task excludes prompts, code and file paths and leaves the public profile unchanged. For pairing only, cancel and use wheretoken login --no-sync.")
	} else if flags.NoSync {
		fmt.Fprintln(a.Stdout, "Pairing only. This login will skip the initial sync and background registration.")
	}
	fmt.Fprintf(a.Stdout, "Open this URL to connect your device:\n\n%s\n\nWaiting for approval...\n", verify)
	if a.OpenURL != nil {
		_ = a.OpenURL(verify)
	} else {
		_ = openBrowser(verify)
	}
	deadline := a.Now().Add(10 * time.Minute)
	for a.Now().Before(deadline) {
		a.sleep(time.Second)
		st, err := a.jsonRequest(http.MethodPost, base+"/api/v1/pair/status", mustJSON(map[string]string{
			"display_code":  code,
			"device_secret": secret,
		}), "")
		if err != nil {
			continue
		}
		switch st["status"] {
		case "pending":
			continue
		case "denied":
			fmt.Fprintln(a.Stderr, "device pairing was rejected")
			return ExitFail
		case "expired":
			fmt.Fprintln(a.Stderr, "pairing code expired")
			return ExitFail
		case "consumed":
			fmt.Fprintln(a.Stderr, "pairing code already used. Run wheretoken login again.")
			return ExitFail
		case "approved":
			tok, _ := st["device_token"].(string)
			login, _ := st["user_login"].(string)
			dev, _ := st["device_id"].(string)
			hmacKey, _ := st["source_hmac_key"].(string)
			key, err := base64.RawURLEncoding.DecodeString(hmacKey)
			if err != nil || len(key) != 32 || !refreshLoginOK(login) || strings.TrimSpace(tok) == "" || strings.TrimSpace(dev) == "" {
				fmt.Fprintln(a.Stderr, "invalid pairing response. Run wheretoken login again.")
				return ExitFail
			}
			approved := credstore.Pairing{Login: login, DeviceID: dev, HMAC: hmacKey, Token: tok, Service: serviceID(base)}
			binding, err := a.loginBinding(home, base, prior, approved, flags, st)
			if err == nil {
				err = pairings.ReplaceWith(prior, func() (credstore.Pairing, error) {
					if a.hostedBase() != base {
						return credstore.Pairing{}, credstore.ErrChanged
					}
					if binding != "" {
						if e := a.enrollSource(base, binding, prior, &approved, flags); e != nil {
							return credstore.Pairing{}, e
						}
					}
					return approved, nil
				})
			}
			if err != nil {
				if _, advertised := st["usage_binding_version"]; advertised || errors.Is(err, errUpgradeSource) {
					// A credential backend can report an error after committing.
					// Recover and confirm the token is unused before revoking.
					if cur, e := pairings.Snapshot(); e == nil && cur.Token != tok {
						a.discardApproval(base, tok)
					}
				}
				fmt.Fprintln(a.Stderr, err)
				return ExitFail
			}
			if binding != "" && prior.Token != "" && prior.Token != tok && prior.HMAC == approved.HMAC && prior.DeviceID == approved.DeviceID && checkPairingService(prior, base) == nil {
				a.discardApproval(base, prior.Token)
			}
			// Never call the scheduler inside ReplaceWith. Its lock ordering
			// requires that the pairing lock has already been released.
			if prior.Token != "" {
				a.removePairingSchedule(home, prior)
			}
			fmt.Fprintf(a.Stdout, "✓ Signed in as %s\n✓ Device connected\n", login)
			if flags.NoSync {
				fmt.Fprintf(a.Stdout, "\nOpen:\n%s\n", base)
				return ExitOK
			}
			fmt.Fprintln(a.Stdout, "Syncing aggregated usage and a sanitized profile snapshot. Prompts, code and file paths stay on this device.")
			scanned := a.doScan(home, flags.Quiet, flags.Offline, flags.ASCII)
			_, sources, syncErr := a.syncResult(flags, home, scanned, approved)
			if syncErr != nil {
				fmt.Fprintln(a.Stderr, "! Initial sync failed. Run wheretoken sync to retry.")
				return ExitFail
			}
			if requestAuto && binding != "" {
				if err := a.enableAutoSync(home, approved); err != nil {
					fmt.Fprintln(a.Stderr, "Private background sync could not start. Check wheretoken sync auto status.")
				} else {
					fmt.Fprintln(a.Stdout, "✓ Private background sync enabled. Stop it with wheretoken sync auto off.")
				}
			}
			fmt.Fprintf(a.Stdout, "✓ Scanned local usage\n✓ Synced %d sources\n\nOpen:\n%s\n", sources, base)
			return ExitOK
		}
	}
	fmt.Fprintln(a.Stderr, "timed out waiting for approval")
	return ExitFail
}

func (a *App) removePairingSchedule(home adapter.Home, old credstore.Pairing) {
	if err := a.disableAutoSyncFor(home, old); err != nil {
		fmt.Fprintln(a.Stderr, "Could not remove the previous private sync task. Retry wheretoken sync auto off.")
	}
}

func (a *App) runLogout(flags Flags, home adapter.Home) int {
	pairings := a.pairings(home)
	old, err := pairings.Snapshot()
	tok := old.Token
	if err != nil {
		fmt.Fprintln(a.Stderr, "could not read device token. Retry wheretoken logout.")
		return ExitFail
	}
	if tok == "" {
		if old.Service != "" && old.Login == "" && old.DeviceID == "" && old.HMAC == "" && pairings.Clear(old) == nil {
			fmt.Fprintln(a.Stdout, "logged out")
			return ExitOK
		}
		fmt.Fprintln(a.Stderr, "not logged in")
		return ExitFail
	}
	base := a.hostedBase()
	if err := checkPairingService(old, base); err != nil {
		fmt.Fprintln(a.Stderr, err, "Local credentials were not deleted.")
		return ExitFail
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/devices/self/revoke", nil)
	if err != nil {
		fmt.Fprintln(a.Stderr, "invalid server URL. Local credentials were not deleted.")
		return ExitFail
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := a.pairedDo(home, old, a.doHTTP)(req)
	if err != nil {
		fmt.Fprintln(a.Stderr, "could not revoke device on server")
		fmt.Fprintln(a.Stderr, "local credentials were not deleted; retry when online")
		return ExitFail
	}
	defer res.Body.Close()
	if (res.StatusCode < 200 || res.StatusCode >= 300) && res.StatusCode != http.StatusUnauthorized {
		fmt.Fprintf(a.Stderr, "revoke failed: HTTP %d\n", res.StatusCode)
		return ExitFail
	}
	// The server has revoked this credential. Retire its task even if
	// local credential deletion must be retried. A racing replacement
	// keeps its own permission through the pairing-specific check.
	clearErr := pairings.Clear(old)
	a.removePairingSchedule(home, old)
	if clearErr != nil {
		fmt.Fprintln(a.Stderr, clearErr, "Retry wheretoken logout.")
		return ExitFail
	}
	fmt.Fprintln(a.Stdout, "logged out")
	return ExitOK
}

func defaultDeviceLabel(goos, arch string) string {
	switch goos {
	case "darwin":
		return "Mac"
	case "windows":
		return "Windows PC"
	case "linux":
		return "Linux"
	default:
		return goos + " " + arch
	}
}

func (a *App) sleep(d time.Duration) {
	if a.Sleep != nil {
		a.Sleep(d)
		return
	}
	time.Sleep(d)
}

func (a *App) doHTTP(req *http.Request) (*http.Response, error) {
	if a.HTTPDo != nil {
		return a.HTTPDo(req)
	}
	if err := refuseProductionFromTest(req); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 2 * time.Minute, CheckRedirect: stopHostedRedirect}
	return client.Do(req)
}

// refuseProductionFromTest stops a unit test from dialing the public host
// when nobody set a loopback WHERETOKEN_HOSTED_URL. EOF after that dial is
// not evidence the server skipped a write.
func refuseProductionFromTest(req *http.Request) error {
	if flag.Lookup("test.v") == nil || req == nil || req.URL == nil {
		return nil
	}
	if strings.EqualFold(req.URL.Hostname(), "wheretoken.plainlist.space") {
		return errors.New("refusing to dial wheretoken.plainlist.space from a test")
	}
	return nil
}

func (a *App) jsonRequest(method, url string, body []byte, bearer string) (map[string]any, error) {
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := a.doHTTP(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func openBrowser(u string) error {
	for _, c := range [][]string{{"open", u}, {"xdg-open", u}} {
		if err := exec.Command(c[0], c[1:]...).Start(); err == nil {
			return nil
		}
	}
	return fmt.Errorf("open browser")
}
