// Command wheretoken-history applies an independently reviewed, closed-day
// recovery from stdin. It has no network listener or client credentials.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// The wire format mirrors the counters printed by sync reconcile. Use
// integer fields throughout: token amounts must never pass through float64.
type Counter struct {
	Vendor, Model                               string
	Miss, Read, Create, Output, Requests, Turns int64
}
type Day struct {
	Date, Tool, Reason, Source string
	Before, Reported           []Counter
}
type Plan struct {
	User, Device int64
	Evidence     string
	Days         []Day
}
type snapshot struct {
	Counter
	Revision                             int64
	Quality, Derivation, Source, Updated string
	Writer                               sql.NullInt64
}
type lockedDay struct {
	Day
	Original []snapshot
	amended  []Counter // exclude from the original history-v1 digest
}

func (d lockedDay) stored() []Counter {
	if d.amended != nil {
		return d.amended
	}
	return d.Day.stored()
}

var reject = errors.New("history or evidence mismatch")

func counters(c []Counter) string {
	rows := make([][8]any, 0, len(c))
	for _, r := range c {
		rows = append(rows, [8]any{r.Vendor, r.Model, r.Miss, r.Read, r.Create, r.Output, r.Requests, r.Turns})
	}
	data, _ := json.Marshal(rows)
	return string(data)
}

func validRows(c []Counter) bool {
	var total int64
	for i, r := range c {
		if min(r.Miss, r.Read, r.Create, r.Output, r.Requests, r.Turns) < 0 {
			return false
		}
		for _, v := range []int64{r.Miss, r.Read, r.Create, r.Output} {
			if v > math.MaxInt64-total {
				return false
			}
			total += v
		}
		if i > 0 && (c[i-1].Vendor > r.Vendor || c[i-1].Vendor == r.Vendor && c[i-1].Model >= r.Model) {
			return false
		}
	}
	return true
}

func (d Day) stored() []Counter {
	if d.Reason == "retain_metadata" {
		return d.Before
	}
	return d.Reported
}

func (d Day) valid() bool {
	ts, err := time.Parse(time.DateOnly, d.Date)
	if err != nil || !ts.Add(48*time.Hour).Before(time.Now()) || strings.TrimSpace(d.Tool) == "" || strings.ToLower(d.Tool) != d.Tool || d.Tool == "cursor" || len(d.Source) != 64 || strings.Trim(d.Source, "0123456789abcdef") != "" || len(d.Before) == 0 || !validRows(d.Before) || !validRows(d.Reported) {
		return false
	}
	if d.Reason == "withdraw_fixture" {
		return d.Reported != nil && len(d.Reported) == 0
	}
	if len(d.Reported) == 0 {
		return false
	}
	if d.Reason != "retain_metadata" && d.Reason != "replace_fixture" && d.Reason != "remove_replay" {
		return false
	}
	old := map[[2]string]Counter{}
	for _, b := range d.Before {
		old[[2]string{b.Vendor, b.Model}] = b
	}
	lower := false
	for _, r := range d.Reported {
		key := [2]string{r.Vendor, r.Model}
		b, ok := old[key]
		if !ok {
			return false
		}
		delete(old, key)
		if d.Reason == "replace_fixture" {
			if r.Miss|r.Read|r.Create|r.Output == 0 || r.Requests == 0 || b == r {
				return false
			}
			continue
		}
		if b.Miss < r.Miss || b.Read < r.Read || b.Create < r.Create || b.Output < r.Output || b.Requests < r.Requests || b.Turns < r.Turns {
			return false
		}
		changed := b.Miss != r.Miss || b.Read != r.Read || b.Create != r.Create || b.Output != r.Output
		if d.Reason == "retain_metadata" && changed {
			return false
		}
		if d.Reason == "remove_replay" && (r.Turns != b.Turns || changed != (r.Requests < b.Requests)) {
			return false
		}
		lower = lower || changed
	}
	if d.Reason == "remove_replay" && !lower {
		return false
	}
	if len(old) != 0 && d.Reason != "retain_metadata" {
		return false
	}
	for _, r := range old {
		if r.Miss|r.Read|r.Create|r.Output != 0 {
			return false
		}
	}
	return true
}

func (p Plan) validate() error {
	if p.User <= 0 || p.Device <= 0 || len(p.Days) == 0 || len(p.Days) > 1000 || len(p.Evidence) != 64 || strings.Trim(p.Evidence, "0123456789abcdef") != "" {
		return reject
	}
	seen := map[[2]string]bool{}
	for _, d := range p.Days {
		k := [2]string{d.Date, d.Tool}
		if seen[k] || !d.valid() {
			return reject
		}
		seen[k] = true
	}
	return nil
}

const keySQL = "user_id=? AND device_id=? AND tool=? AND date=?"

func load(ctx context.Context, tx *sql.Tx, p Plan, d Day) ([]snapshot, error) {
	args := []any{p.User, p.Device, d.Tool, d.Date}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_retired_keys WHERE "+keySQL, args...).Scan(&n); err != nil || n != 0 {
		return nil, reject
	}
	rows, err := tx.QueryContext(ctx, `SELECT vendor,model,miss,cache_read,cache_create,output,requests,user_turns,revision,quality,derivation,source_key_hash,CAST(updated_at AS CHAR),writer_device_id,source_scope,tool FROM usage_daily_model WHERE `+keySQL+" FOR UPDATE", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []snapshot{}
	for rows.Next() {
		var s snapshot
		var scope, tool string
		if err := rows.Scan(&s.Vendor, &s.Model, &s.Miss, &s.Read, &s.Create, &s.Output, &s.Requests, &s.Turns, &s.Revision, &s.Quality, &s.Derivation, &s.Source, &s.Updated, &s.Writer, &scope, &tool); err != nil {
			return nil, err
		}
		if scope != "device_local" || tool != d.Tool || s.Source != d.Source || s.Revision < 0 || s.Revision == math.MaxInt64 || s.Writer.Valid && s.Writer.Int64 != 0 && s.Writer.Int64 != p.Device || len(out) > 0 && s.Source != out[0].Source {
			return nil, reject
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Vendor != b.Vendor {
			return a.Vendor < b.Vendor
		}
		return a.Model < b.Model
	})
	return out, rows.Err()
}

func one(ctx context.Context, tx *sql.Tx, stmt string, args ...any) error {
	res, err := tx.ExecContext(ctx, stmt, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return reject
	}
	return nil
}

func expected(d lockedDay) []snapshot {
	out := []snapshot{}
	for i, c := range d.stored() {
		x := d.Original[i]
		if c != x.Counter {
			x.Counter = c
			x.Revision++
		}
		out = append(out, x)
	}
	return out
}

func write(ctx context.Context, tx *sql.Tx, p Plan, d lockedDay, id string, undo bool) error {
	key := []any{p.User, p.Device, d.Tool, d.Date}
	after := expected(d)
	for i, o := range d.Original {
		match := append(key[:4:4], o.Source, o.Vendor, o.Model)
		where := keySQL + " AND source_scope='device_local' AND source_key_hash=? AND vendor=? AND model=? AND revision=?"
		var err error
		if d.Reason == "withdraw_fixture" {
			if undo {
				args := append(match, o.Miss, o.Read, o.Create, o.Output, o.Requests, o.Turns, o.Revision, o.Quality, o.Derivation, o.Updated, o.Writer)
				err = one(ctx, tx, `INSERT INTO usage_daily_model(user_id,device_id,tool,date,source_scope,source_key_hash,vendor,model,miss,cache_read,cache_create,output,requests,user_turns,revision,quality,derivation,updated_at,writer_device_id)
 VALUES(?,?,?,?,'device_local',?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
			} else {
				err = one(ctx, tx, "DELETE FROM usage_daily_model WHERE "+where, append(match, o.Revision)...)
			}
		} else if x := after[i]; x != o {
			if undo {
				x, o = o, x
			}
			args := []any{x.Miss, x.Read, x.Create, x.Output, x.Requests, x.Turns, x.Revision}
			err = one(ctx, tx, "UPDATE usage_daily_model SET miss=?,cache_read=?,cache_create=?,output=?,requests=?,user_turns=?,revision=? WHERE "+where, append(append(args, match...), o.Revision)...)
		}
		if err != nil {
			return err
		}
	}
	if undo {
		return one(ctx, tx, "UPDATE usage_history_repairs SET reverted_at=UTC_TIMESTAMP() WHERE "+keySQL+" AND repair_id=? AND reverted_at IS NULL", append(key, id)...)
	}
	orig, err := json.Marshal(d.Original)
	if err != nil {
		return err
	}
	return one(ctx, tx, `INSERT INTO usage_history_repairs(user_id,device_id,tool,date,source_key_hash,repair_id,reason,before_json,stored_json,reported_json,applied_at) VALUES(?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP())`, append(key, d.Original[0].Source, id, d.Reason, orig, counters(d.stored()), counters(d.Reported))...)
}

func run(ctx context.Context, db *sql.DB, p Plan, apply, undo string, check bool) (string, error) {
	return execute(ctx, db, p, apply, undo, check, "", nil)
}

func execute(ctx context.Context, db *sql.DB, p Plan, apply, undo string, check bool, parent string, a *Amendment) (string, error) {
	if a != nil {
		p = a.Previous
	}
	if (parent != "") != (a != nil) || p.validate() != nil || apply != "" && undo != "" || check && undo == "" {
		return "", reject
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var user int64
	if tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=? AND deleted_at IS NULL FOR UPDATE", p.User).Scan(&user) != nil || user != p.User {
		return "", reject
	}
	// A withdrawal can remove the very last usage row. Its active audit
	// still identifies the source. Refuse ambiguous ownership even if one
	// matching row exists. The loop below checks every original image.
	var first, last int64
	err = tx.QueryRowContext(ctx, `SELECT MIN(user_id), MAX(user_id) FROM (
		SELECT user_id FROM usage_daily_model WHERE device_id=? AND source_scope='device_local'
		UNION ALL SELECT user_id FROM usage_history_repairs WHERE device_id=? AND reverted_at IS NULL
	) owners`, p.Device, p.Device).Scan(&first, &last)
	if err != nil || first != p.User || last != p.User {
		return "", reject
	}
	previous := undo
	if a != nil {
		previous = parent
	}
	locked := make([]lockedDay, 0, len(p.Days))
	var retained, replacement lockedDay
	for _, d := range p.Days {
		current, err := load(ctx, tx, p, d)
		if err != nil {
			return "", err
		}
		target := a != nil && d.Tool == a.Tool && d.Date == a.Date
		inactive := target && undo != ""
		l := lockedDay{Day: d, Original: current}
		var active int
		err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_history_repairs WHERE "+keySQL+" AND reverted_at IS NULL", p.User, p.Device, d.Tool, d.Date).Scan(&active)
		if err != nil || previous == "" && active != 0 || previous != "" && active != 1 {
			return "", reject
		}
		if previous != "" {
			l, err = readApproval(ctx, tx, p, l, previous, inactive)
			if err != nil {
				return "", err
			}
		}
		if len(l.Original) != len(d.Before) {
			return "", reject
		}
		for i, o := range l.Original {
			if o.Counter != d.Before[i] || o.Source != d.Source {
				return "", reject
			}
		}
		if target {
			retained = l
			replacement, err = a.replacement(l)
			if err != nil {
				return "", err
			}
		}
		if inactive {
			child, err := readApproval(ctx, tx, p, replacement, undo, false)
			if err != nil || !slices.Equal(child.Original, l.Original) || !slices.Equal(current, expected(replacement)) {
				return "", reject
			}
		} else if previous != "" && !slices.Equal(current, expected(l)) {
			return "", reject
		}
		locked = append(locked, l)
	}
	payload, err := json.Marshal([]any{"history-v1", p.User, p.Device, p.Evidence, locked})
	if err != nil {
		return "", err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	if a != nil {
		if parent != digest || replacement.amended == nil {
			return "", reject
		}
		payload, err = json.Marshal([]any{"history-amend-v1", parent, a.Evidence, replacement, replacement.stored()})
		if err != nil {
			return "", err
		}
		digest = fmt.Sprintf("%x", sha256.Sum256(payload))
		locked = []lockedDay{replacement}
	}
	if apply == "" && undo == "" {
		return digest, nil
	}
	if apply != digest && undo != digest {
		return "", reject
	}
	if check {
		return digest, nil
	}
	for _, l := range locked {
		if a != nil && undo == "" {
			if err := activateParent(ctx, tx, p, l, parent, false); err != nil {
				return "", err
			}
		}
		if err := write(ctx, tx, p, l, digest, undo != ""); err != nil {
			return "", err
		}
		if a != nil && undo != "" {
			if err := activateParent(ctx, tx, p, l, parent, true); err != nil {
				return "", err
			}
		}
		if a != nil {
			// No committed state may leave the original and its amendment
			// simultaneously active, or lose either approval record.
			old, err := readApproval(ctx, tx, p, retained, parent, undo == "")
			if err != nil || !slices.Equal(old.Original, retained.Original) {
				return "", reject
			}
			next, err := readApproval(ctx, tx, p, l, digest, undo != "")
			if err != nil || !slices.Equal(next.Original, l.Original) {
				return "", reject
			}
		}
		got, err := load(ctx, tx, p, l.Day)
		if err != nil {
			return "", err
		}
		want := expected(l)
		if undo != "" {
			want = l.Original
		}
		if !slices.Equal(got, want) {
			return "", reject
		}
	}
	return digest, tx.Commit()
}

// Require every field exactly once with the documented spelling, in
// any order. In particular, null and omitted counters are not zeros.
func shape(dec *json.Decoder, typ reflect.Type) bool {
	v, err := dec.Token()
	if err != nil || v == nil {
		return false
	}
	switch typ.Kind() {
	case reflect.Struct:
		if v != json.Delim('{') {
			return false
		}
		seen := map[string]bool{}
		for dec.More() {
			k, err := dec.Token()
			name, ok := k.(string)
			f, exists := typ.FieldByName(name)
			if err != nil || !ok || !exists || seen[name] || !shape(dec, f.Type) {
				return false
			}
			seen[name] = true
		}
		end, e := dec.Token()
		return e == nil && end == json.Delim('}') && len(seen) == typ.NumField()
	case reflect.Slice:
		if v != json.Delim('[') {
			return false
		}
		for dec.More() {
			if !shape(dec, typ.Elem()) {
				return false
			}
		}
		end, e := dec.Token()
		return e == nil && end == json.Delim(']')
	case reflect.String:
		_, ok := v.(string)
		return ok
	case reflect.Int64:
		_, ok := v.(json.Number)
		return ok
	}
	return false
}

func parsePlan(raw []byte, p *Plan) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return shape(dec, reflect.TypeOf(Plan{})) && json.Unmarshal(raw, p) == nil && p.validate() == nil
}

func main() {
	parent := flag.String("amend", "", "original approval digest for one retained replay correction")
	apply := flag.String("apply", "", "apply the previously reviewed digest")
	undo := flag.String("undo", "", "reverse a matching unchanged repair")
	check := flag.String("check", "", "verify a committed repair without changing data")
	flag.Parse()
	fail := func() {
		fmt.Fprintln(os.Stderr, "Recovery not confirmed. Inspect the review and database state before retrying.")
		os.Exit(1)
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<20+1))
	var p Plan

	if flag.NArg() != 0 || err != nil || len(raw) > 4<<20 || os.Getenv("WHERETOKEN_MYSQL_DSN") == "" {
		fail()
	}
	var a *Amendment
	if *parent != "" {
		a = new(Amendment)
		if !parseAmendment(raw, a) {
			fail()
		}
		p = a.Previous
	} else if !parsePlan(raw, &p) {
		fail()
	}
	db, err := sql.Open("mysql", os.Getenv("WHERETOKEN_MYSQL_DSN"))
	if err != nil {
		fail()
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if *check != "" {
		if *apply != "" || *undo != "" {
			fail()
		}
		*undo = *check
	}
	id, err := execute(ctx, db, p, *apply, *undo, *check != "", *parent, a)
	if err != nil {
		fail()
	}
	state := "preview"
	if *check != "" {
		state = "checked"
	} else if *apply != "" {
		state = "applied"
	} else if *undo != "" {
		state = "reverted"
	}
	n := len(p.Days)
	if a != nil {
		n = 1
	}
	fmt.Printf("%s %d tool-days %s\n", state, n, id)
}
