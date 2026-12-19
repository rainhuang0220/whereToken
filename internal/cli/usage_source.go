package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/credstore"
	"github.com/rainhuang0220/whereToken/internal/ledger"
	"github.com/rainhuang0220/whereToken/internal/proclock"
	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

var sourceUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var errSourceIdentity = errors.New("cannot verify ledger identity. Check the original ledger before syncing")
var errSourceEnrollment = errors.New("cannot link this usage source. Check the account and original ledger before retrying login")

// The nonce travels with a backed-up ledger. The wire value is scoped to
// the service and the account. Neither value can authorize a request.
func (a *App) usageBinding(home adapter.Home, p credstore.Pairing, base string) (string, error) {
	return a.ledgerBinding(home, p, base, true)
}

func (a *App) readUsageBinding(home adapter.Home, p credstore.Pairing, base string) (string, error) {
	return a.ledgerBinding(home, p, base, false)
}

func (a *App) ledgerBinding(home adapter.Home, p credstore.Pairing, base string, create bool) (string, error) {
	key, err := base64.RawURLEncoding.DecodeString(p.HMAC)
	if err != nil || len(key) != 32 || checkPairingService(p, base) != nil {
		return "", errSourceIdentity
	}
	path, err := ledger.PathFor(home)
	if err != nil {
		return "", errSourceIdentity
	}
	var id string
	if _, err := os.Stat(path); err == nil {
		if read, e := ledger.OpenReadOnly(path); e == nil {
			id, err = read.Meta(ledger.HostedSourceNonceKey)
			read.Close()
			if err != nil && !create {
				return "", errSourceIdentity
			}
		} else if !create {
			return "", errSourceIdentity
		}
	} else if !os.IsNotExist(err) {
		return "", errSourceIdentity
	}
	if id == "" {
		if !create {
			return "", nil
		}
		release, e := proclock.Lock(a.scanLockPath(home))
		if e != nil {
			return "", errSourceIdentity
		}
		defer release()
		l, e := ledger.Open(path)
		if e != nil {
			return "", errSourceIdentity
		}
		defer l.Close()
		id, err = l.EnsureHostedSourceNonce()
		if err != nil {
			return "", errSourceIdentity
		}
	}
	if raw, e := hex.DecodeString(id); e != nil || len(raw) != 32 {
		return "", errSourceIdentity
	}
	return syncagg.SourceKeyHash(key, "ledger", syncagg.ScopeDeviceLocal, serviceID(base)+"/"+id)
}

var errUpgradeSource = errors.New("Upgrade Hosted before linking a usage source. Local credentials were not replaced.")

// Compute the nonce before taking the pairing lock. Legacy servers cannot
// reattach a returning account or an existing ledger to its original source.
func (a *App) loginBinding(home adapter.Home, base string, prior, approved credstore.Pairing, f Flags, status map[string]any) (string, error) {
	if v, advertised := status["usage_binding_version"]; advertised {
		if v != float64(1) {
			return "", errUpgradeSource
		}
		return a.usageBinding(home, approved, base)
	}
	if f.NewSource || f.ResumeSource != "" || checkPairingService(prior, base) == nil &&
		(prior.HMAC == approved.HMAC || prior.Login != "" && strings.EqualFold(prior.Login, approved.Login)) {
		return "", errUpgradeSource
	}
	existing, err := a.readUsageBinding(home, approved, base)
	if err != nil {
		return "", err
	}
	if existing != "" {
		return "", errUpgradeSource
	}
	return "", nil
}

// Called only inside ReplaceWith. The caller already holds the credential
// lock for both requests, so pairedDo would deadlock here.
func (a *App) enrollSource(base, binding string, prior credstore.Pairing, approved *credstore.Pairing, f Flags) error {
	// Enroll an upgrade in place while its original credential is still
	// available. An already-revoked token proves nothing about its source.
	var enrolled string
	if !f.NewSource && f.ResumeSource == "" && prior.Token != "" && prior.HMAC == approved.HMAC && checkPairingService(prior, base) == nil {
		var err error
		enrolled, err = a.bindDevice(base, prior.Token, binding, "")
		if err != nil && !errors.Is(err, errOldSourceRevoked) && !errors.Is(err, errUnlinkedSource) {
			return err
		}
	}
	choice := f.ResumeSource
	if f.NewSource {
		choice = "new"
	}
	id, err := a.bindDevice(base, approved.Token, binding, choice)
	if err != nil {
		return err
	}
	if enrolled != "" && id != enrolled || f.ResumeSource != "" && id != f.ResumeSource || f.NewSource && id != approved.DeviceID {
		return errSourceEnrollment
	}
	approved.DeviceID = id
	return nil
}

var errOldSourceRevoked = errors.New("device revoked")
var errUnlinkedSource = errors.New("existing usage requires confirmation. For the original ledger, revoke its old credentials then use login --resume-source ID. Use login --new-source only for a different ledger")

func (a *App) bindDevice(base, token, binding, choice string) (string, error) {
	body := mustJSON(map[string]string{"binding": binding, "choice": choice})
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/devices/self/usage-source", bytes.NewReader(body))
	if err != nil {
		return "", errSourceEnrollment
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.doHTTP(req)
	if err != nil {
		return "", errSourceEnrollment
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return "", errOldSourceRevoked
	}
	var out struct {
		ID      string `json:"device_id"`
		Sources []struct {
			ID   string `json:"device_id"`
			From string
			To   string
		} `json:"sources"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&out) != nil {
		return "", errSourceEnrollment
	}
	if res.StatusCode == http.StatusConflict && len(out.Sources) > 0 {
		for _, item := range out.Sources {
			if sourceUUID.MatchString(item.ID) {
				fmt.Fprintf(a.Stderr, "Existing source %s (%q – %q)\n", item.ID, item.From, item.To)
			}
		}
		return "", errUnlinkedSource
	}
	if res.StatusCode != 200 || !sourceUUID.MatchString(out.ID) {
		return "", errSourceEnrollment
	}
	return out.ID, nil
}

// Best effort cleanup only after confirming the token is unused.
func (a *App) discardApproval(base, token string) {
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/devices/self/revoke", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+token)
		if res, e := a.doHTTP(req); e == nil {
			defer res.Body.Close()
			if res.StatusCode == 401 || res.StatusCode >= 200 && res.StatusCode < 300 {
				return
			}
		}
	}
	fmt.Fprintln(a.Stderr, "Check the Hosted device list and revoke unused credentials.")
}
