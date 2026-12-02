package hosted

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/rainhuang0220/whereToken/internal/publicprofile"
)

func (s *server) deleteUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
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
	if err := s.opts.Store.DeleteUsage(r.Context(), user.ID); err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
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
	if err := s.opts.Store.DeleteAccount(r.Context(), user.ID); err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	s.setCookie(w, cookieSession, "", -time.Hour)
	s.setCSRFCookie(w, "")
	w.WriteHeader(http.StatusNoContent)
}

// commitAuthorRoute is one account's opt-in for GitHub commit attribution.
// The device token names the account. A process environment variable cannot
// change another account.
func (s *server) commitAuthorRoute(w http.ResponseWriter, r *http.Request) {
	_, user, err := s.deviceFromBearer(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodGet:
		on, err := s.opts.Store.CommitAuthorEnabled(r.Context(), user.ID)
		if err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		writeCommitAuthor(w, user, on)
	case http.MethodPost:
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.Enabled == nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if *body.Enabled {
			if _, ok := publicprofile.GitHubNoreply(user.GitHubID, user.Login); !ok {
				http.Error(w, "commit author unavailable", http.StatusBadRequest)
				return
			}
		}
		if err := s.opts.Store.SetCommitAuthor(r.Context(), user.ID, *body.Enabled); err != nil {
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		writeCommitAuthor(w, user, *body.Enabled)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func writeCommitAuthor(w http.ResponseWriter, user User, enabled bool) {
	email := ""
	if enabled {
		email, _ = publicprofile.GitHubNoreply(user.GitHubID, user.Login)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"enabled": enabled, "noreply": email})
}
