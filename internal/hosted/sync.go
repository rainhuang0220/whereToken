package hosted

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rainhuang0220/whereToken/internal/syncagg"
)

func (s *server) putSyncBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limit(r, "sync", 30) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	dev, user, err := s.deviceFromBearer(r)
	if err != nil {
		writeDeviceLookupError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	batch, err := syncagg.DecodeBatch(raw)
	if err != nil {
		http.Error(w, "invalid schema", http.StatusBadRequest)
		return
	}
	dev, err = s.opts.Store.usageDevice(r.Context(), dev)
	if err != nil {
		writeDeviceLookupError(w, err)
		return
	}
	if batch.DeviceID != "" && batch.DeviceID != dev.PublicID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !validBatchOwner(batch, dev, user) {
		http.Error(w, "invalid batch identity", http.StatusBadRequest)
		return
	}
	if len(batch.DailyModelUsage) > 20000 || len(batch.Sources) > 32 {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	manual := r.Header.Get("X-WhereToken-Sync") == "manual"
	if err := s.opts.Store.syncBatchMode(r.Context(), user.ID, dev, batch, r.Header.Get("X-WhereToken-Usage-Source"), manual); err != nil {
		switch err {
		case errSyncPaused:
			writeSyncPaused(w)
		case errSourceChoice, errSourceConflict:
			w.Header().Set("X-WhereToken-Usage-Source", "required")
			http.Error(w, "upgrade and confirm usage source", 409)
		case ErrUnauthorized:
			writeDeviceLookupError(w, err)
		case errReconciliationRequired:
			w.Header().Set("X-WhereToken-Reconcile", "required")
			http.Error(w, "reconciliation required", http.StatusConflict)
		case errInvalidReconciliation:
			http.Error(w, "invalid sync keys", http.StatusBadRequest)
		case ErrStaleRevision:
			http.Error(w, "stale revision", http.StatusConflict)
		case ErrRevisionClash, ErrIdempotency:
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, "server error", http.StatusInternalServerError)
		}
		return
	}
	w.WriteHeader(http.StatusOK)
}

func writeSyncPaused(w http.ResponseWriter) {
	w.Header().Set("X-WhereToken-Sync", "paused")
	http.Error(w, "sync paused after deletion", http.StatusConflict)
}

func (s *server) deviceRoutes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/devices/")
	if strings.HasSuffix(path, "/revoke") && r.Method == http.MethodPost {
		id := strings.TrimSuffix(path, "/revoke")
		id = strings.Trim(id, "/")
		user, sess, err := s.currentUser(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !s.requireCSRF(w, r, sess) {
			return
		}
		if err := s.opts.Store.RevokeDevice(r.Context(), user.ID, id); err != nil {
			if errors.Is(err, ErrNotFound) {
				http.Error(w, "not found", http.StatusNotFound)
			} else {
				http.Error(w, "server error", http.StatusInternalServerError)
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.NotFound(w, r)
}

func (s *server) revokeSelf(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	dev, _, err := s.deviceFromBearer(r)
	if err != nil {
		writeDeviceLookupError(w, err)
		return
	}
	if err := s.opts.Store.RevokeDevice(r.Context(), dev.UserID, dev.PublicID); err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Logout treats 401 as confirmation that the device credential is no
// longer valid. An unavailable store must leave that credential retryable.
func writeDeviceLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrUnauthorized) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	http.Error(w, "service unavailable", http.StatusServiceUnavailable)
}

func (s *server) deviceFromBearer(r *http.Request) (Device, User, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return Device{}, User{}, ErrUnauthorized
	}
	return s.opts.Store.DeviceByToken(r.Context(), strings.TrimPrefix(h, "Bearer "))
}
