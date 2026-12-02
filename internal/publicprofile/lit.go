package publicprofile

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// LitDaysPrefix marks a known activity baseline. An empty VerifiedWall.LitDays
// means the published cells were not recorded. It is not an empty wall.
const LitDaysPrefix = "v1:"

// EncodeLitDays records calendar dates whose token cell is measured and
// positive. Unknown, empty, and future cells are not in the list. The same
// dates always encode to the same string.
func EncodeLitDays(s Snapshot) string {
	days := litDates(s)
	sort.Strings(days)
	return LitDaysPrefix + strings.Join(days, ",")
}

// NewlyLit reports whether candidate has a measured active token day that
// baseline does not. baseline must come from EncodeLitDays. A missing
// baseline returns false so an unknown wall cannot bypass the usage gate.
// A day that leaves the lit set is not a reason to publish.
func NewlyLit(baseline string, candidate Snapshot) bool {
	if !strings.HasPrefix(baseline, LitDaysPrefix) {
		return false
	}
	known := map[string]struct{}{}
	body := strings.TrimPrefix(baseline, LitDaysPrefix)
	if body != "" {
		for _, day := range strings.Split(body, ",") {
			if day != "" {
				known[day] = struct{}{}
			}
		}
	}
	for _, day := range litDates(candidate) {
		if _, ok := known[day]; !ok {
			return true
		}
	}
	return false
}

func litDates(s Snapshot) []string {
	ser := tokenSeries(s)
	var out []string
	for i, date := range s.Activity.Dates {
		if i >= len(ser.States) || i >= len(ser.Values) {
			continue
		}
		if ser.States[i] == CellActive && ser.Values[i] > 0 && validLocalDate(date) {
			out = append(out, date)
		}
	}
	return out
}

// GitHubNoreply is the account's own GitHub private email,
// id+login@users.noreply.github.com. It is empty when the id or login is
// not one GitHub issued. Callers must not substitute a different address.
func GitHubNoreply(id int64, login string) (string, bool) {
	if id <= 0 || !githubLogin(login) {
		return "", false
	}
	return fmt.Sprintf("%d+%s@users.noreply.github.com", id, login), true
}

func githubLogin(login string) bool {
	if login == "" || len(login) > 39 {
		return false
	}
	for i, r := range login {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i > 0 && i < len(login)-1:
		default:
			return false
		}
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}
