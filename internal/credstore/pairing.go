package credstore

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/rainhuang0220/whereToken/internal/proclock"
)

// Pairing is a single authorization. Never log it or combine fields from
// different snapshots, even when the token appears to be unchanged.
type Pairing struct {
	Login, DeviceID, HMAC, Token string
	Service                      string `json:",omitempty"`
}

type Pairings struct {
	store Store
	lock  string
}

const pendingKey = "pairing-undo-v1"

var (
	ErrChanged       = errors.New("device pairing changed")
	errUnavailable   = errors.New("local credentials unavailable")
	ErrCommitUnknown = errors.New("pairing commit could not be confirmed. Check the signed-in device before retrying")
)
var fields = [...]string{KeyLogin, KeyDeviceID, KeyHMAC, KeyService, KeyDeviceToken}

func NewPairings(store Store, configDir string) Pairings {
	// The macOS service is per user, even across alternate data roots.
	if c, ok := store.(*chain); ok {
		if _, ok := c.os.(*cmdStore); ok {
			root, err := os.UserConfigDir()
			if err != nil {
				return Pairings{}
			}
			configDir = filepath.Join(root, "whereToken")
		}
	}
	return Pairings{store, filepath.Join(configDir, "hosted", "pairing.lock")}
}

func read(s Store, key string) (string, error) {
	v, err := s.Get(key)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", errUnavailable
	}
	return v, nil
}

func readTuple(s Store) (Pairing, error) {
	var p Pairing
	for i, field := range []*string{&p.Login, &p.DeviceID, &p.HMAC, &p.Service, &p.Token} {
		v, err := read(s, fields[i])
		if err != nil {
			return Pairing{}, err
		}
		*field = v
	}
	return p, nil
}

func (p Pairings) current() (Pairing, error) {
	// A legacy file pairing is usable only if the primary store is empty.
	if c, ok := p.store.(*chain); ok && c.os != nil {
		v, err := readTuple(c.os)
		if err != nil || v != (Pairing{}) {
			return v, err
		}
		return readTuple(c.file)
	}
	return readTuple(p.store)
}

func (p Pairings) write(key, value string) bool {
	if value == "" {
		if err := p.store.Delete(key); err != nil && !errors.Is(err, ErrNotFound) {
			return false
		}
	} else if p.store.Set(key, value) != nil {
		return false
	}
	got, err := read(p.store, key)
	return err == nil && got == value
}

// Hide the sign-in marker until all metadata is visible, including for
// readers still running an older version. Rewriting each field also moves
// a complete legacy file pairing into the primary store.
func (p Pairings) install(v Pairing) bool {
	if !p.write(KeyDeviceToken, "") {
		return false
	}
	for i, value := range []string{v.Login, v.DeviceID, v.HMAC, v.Service, v.Token} {
		if !p.write(fields[i], value) {
			return false
		}
	}
	got, err := p.current()
	return err == nil && got == v
}

func journal(v Pairing) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// The undo record remains in the same protected backend until the entire
// replacement has been read back. Recovery is idempotent across crashes.
func (p Pairings) recover() error {
	// A stale file journal can never authorize replacing a primary tuple.
	backend := p.store
	if c, ok := p.store.(*chain); ok && c.os != nil {
		backend = c.os
	}
	pending, err := read(backend, pendingKey)
	if err != nil || pending == "" {
		if c, ok := p.store.(*chain); ok && err == nil && c.os != nil {
			// Files pre-dating this protocol need no journal. Refuse a partial
			// file transaction if the primary is empty.
			legacy, readErr := read(c.file, pendingKey)
			if readErr != nil || legacy != "" {
				if cur, e := readTuple(c.os); e != nil || cur == (Pairing{}) {
					return errUnavailable
				}
			}
		}
		return err
	}
	raw, err := base64.RawURLEncoding.DecodeString(pending)
	var old Pairing
	if err != nil || json.Unmarshal(raw, &old) != nil || journal(old) != pending {
		return errUnavailable
	}
	// A refused first deletion has left the complete old tuple in place.
	current, err := p.current()
	if err != nil || (current != old && !p.install(old)) || !p.write(pendingKey, "") {
		return errUnavailable
	}
	return nil
}

func (p Pairings) locked(wait bool, fn func(Pairing) error) error {
	if p.lock == "" {
		return errUnavailable
	}
	var release proclock.Unlock
	var err error
	if wait {
		release, err = proclock.Lock(p.lock)
	} else {
		var acquired bool
		release, acquired, err = proclock.TryLock(p.lock)
		if !acquired {
			return errUnavailable
		}
	}
	if err != nil {
		return errUnavailable
	}
	defer release()
	if err := p.recover(); err != nil {
		return err
	}
	v, err := p.current()
	if err != nil {
		return err
	}
	return fn(v)
}

func (p Pairings) Snapshot() (v Pairing, err error) {
	err = p.locked(true, func(cur Pairing) error { v = cur; return nil })
	return
}

// TrySnapshot lets opportunistic sync yield to a concurrent device request.
func (p Pairings) TrySnapshot() (v Pairing, err error) {
	err = p.locked(false, func(cur Pairing) error { v = cur; return nil })
	return
}

// WithCurrent serializes the final authorization check and one bounded
// action. Never hold this lock during scans or interactive login approval.
func (p Pairings) WithCurrent(want Pairing, fn func() error) error {
	return p.locked(true, func(cur Pairing) error {
		if cur != want {
			return ErrChanged
		}
		return fn()
	})
}

func (p Pairings) Replace(old, next Pairing) error {
	return p.ReplaceWith(old, func() (Pairing, error) { return next, nil })
}

// ReplaceWith prepares and commits a replacement only if the initial
// snapshot still matches. The callback runs under the pairing lock and must
// not reenter Pairings, wait for a scan, or ask for interactive approval.
func (p Pairings) ReplaceWith(old Pairing, prepare func() (Pairing, error)) error {
	return p.WithCurrent(old, func() error {
		next, err := prepare()
		if err != nil {
			return err
		}
		// A legacy writer or external credential manager might not take our lock.
		if current, err := p.current(); err != nil {
			return err
		} else if current != old {
			return ErrChanged
		}
		if !p.write(pendingKey, journal(old)) {
			return errUnavailable
		}
		if !p.install(next) {
			_ = p.recover()
			return errUnavailable
		}
		if !p.write(pendingKey, "") {
			// A backend may have removed the record before reporting an error.
			// Resolve the commit point from storage, never from that reply alone.
			pending, err := read(p.store, pendingKey)
			if err != nil {
				return ErrCommitUnknown
			}
			if pending != "" {
				if p.recover() != nil {
					return ErrCommitUnknown
				}
				return errUnavailable
			}
			if got, err := p.current(); err != nil || got != next {
				return ErrCommitUnknown
			}
		}
		return nil
	})
}

// Clear follows a successful remote revoke. Never restore revoked secrets.
// Keep the token until the per-device fields are gone so cleanup can
// retry after a 401. Never remove the service binding ahead of the token.
func (p Pairings) Clear(old Pairing) error {
	return p.WithCurrent(old, func() error {
		for _, key := range []string{KeyLogin, KeyDeviceID, KeyHMAC, KeyDeviceToken, KeyService} {
			if !p.write(key, "") {
				return errUnavailable
			}
		}
		return nil
	})
}
