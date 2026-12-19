package hosted

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const pairAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

type pairPending struct {
	rawToken string
	login    string
	deviceID string
	hmacKey  []byte
}

func (s *server) pairStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limit(r, "pair-start", 10) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var in struct {
		OS            string `json:"os"`
		Arch          string `json:"arch"`
		ClientVersion string `json:"client_version"`
		Label         string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && err.Error() != "EOF" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	code, err := s.opts.Store.newDisplayCode(r.Context())
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	secret, secretHash, err := newOpaqueToken()
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	meta := DeviceMeta{Label: in.Label, OS: in.OS, Arch: in.Arch, ClientVersion: in.ClientVersion}
	exp := s.opts.Now().Add(10 * time.Minute)
	if err := s.opts.Store.CreatePairChallenge(r.Context(), code, secretHash, meta, exp); err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"display_code":     formatCode(code),
		"device_secret":    secret,
		"expires_at":       exp.UTC().Format(time.RFC3339),
		"verification_url": s.opts.Config.PublicURL + "/pair/" + formatCode(code),
	})
}

func (s *server) pairStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limit(r, "pair-status", 30) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var in struct {
		DisplayCode  string `json:"display_code"`
		DeviceSecret string `json:"device_secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	status, v, err := s.opts.Store.pollPair(r.Context(), normalizeCode(in.DisplayCode), in.DeviceSecret, s.opts.Now)
	if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrNotFound) {
		http.Error(w, "unauthorized", 401)
		return
	}
	if err != nil {
		http.Error(w, "server error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if status == "approved" {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":                status,
			"usage_binding_version": 1,
			"device_token":          v.rawToken,
			"user_login":            v.login,
			"device_id":             v.deviceID,
			"source_hmac_key":       base64.RawURLEncoding.EncodeToString(v.hmacKey),
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
}

func (s *server) getPairChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, _, err := s.currentUser(r); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	code := normalizeCode(r.URL.Query().Get("code"))
	if code == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ch, err := s.opts.Store.GetPairChallenge(r.Context(), code)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"display_code":   formatCode(code),
		"label":          ch.Meta.Label,
		"os":             ch.Meta.OS,
		"arch":           ch.Meta.Arch,
		"client_version": ch.Meta.ClientVersion,
		"expires_at":     ch.ExpiresAt.UTC().Format(time.RFC3339),
		"consumed":       ch.ConsumedAt.Valid,
		"denied":         ch.DeniedAt.Valid,
	})
}

func (s *server) pairConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, sess, err := s.currentUser(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.requireCSRF(w, r, sess) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var in struct {
		DisplayCode string `json:"display_code"`
		Accept      bool   `json:"accept"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	meta, err := s.opts.Store.decidePair(r.Context(), normalizeCode(in.DisplayCode), user.ID, &sess, in.Accept, s.opts.Now)
	switch err {
	case nil:
	case ErrUnauthorized:
		http.Error(w, "unauthorized", 401)
		return
	case ErrNotFound:
		http.Error(w, "not found", 404)
		return
	case errPairClosed:
		http.Error(w, "expired", 410)
		return
	default:
		http.Error(w, "server error", 500)
		return
	}
	if !in.Accept {
		w.WriteHeader(http.StatusOK)
		return
	}
	if meta.Label == "" {
		meta.Label = meta.OS + " " + meta.Arch
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "approved", "device_id": meta.Reserved, "label": meta.Label,
	})
}

func formatCode(code string) string {
	code = normalizeCode(code)
	if len(code) == 8 {
		return code[:4] + "-" + code[4:]
	}
	return code
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

func (s *server) limit(r *http.Request, bucket string, perMin int) bool {
	ip := r.RemoteAddr
	if i := strings.LastIndex(ip, ":"); i >= 0 {
		ip = ip[:i]
	}
	key := bucket + "\x00" + ip
	now := s.opts.Now()
	s.limMu.Lock()
	defer s.limMu.Unlock()
	hits := s.limiter[key]
	var kept []time.Time
	cut := now.Add(-time.Minute)
	for _, ts := range hits {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= perMin {
		s.limiter[key] = kept
		return false
	}
	s.limiter[key] = append(kept, now)
	return true
}
