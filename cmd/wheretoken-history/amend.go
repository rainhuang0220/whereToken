package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// Amend exactly one retained day. The full previous plan binds the original
// owner, source and audit batch. The operator cannot supply a new stored image.
type Amendment struct {
	Previous             Plan
	Evidence, Tool, Date string
	Reported             []Counter
}

func parseAmendment(raw []byte, a *Amendment) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return shape(dec, reflect.TypeOf(Amendment{})) && json.Unmarshal(raw, a) == nil && a.Previous.validate() == nil
}

// Validate the replay reduction against the previous *client* report. Deduct
// just that difference from the retained image. Missing request-only rows,
// extra requests and turns remain intact.
func (a Amendment) replacement(d lockedDay) (lockedDay, error) {
	if d.Reason != "retain_metadata" || a.Evidence == a.Previous.Evidence ||
		len(a.Evidence) != 64 || strings.Trim(a.Evidence, "0123456789abcdef") != "" {
		return lockedDay{}, reject
	}
	replay := d.Day
	replay.Reason = "remove_replay"
	replay.Before, replay.Reported = d.Reported, a.Reported
	if !replay.valid() {
		return lockedDay{}, reject
	}
	d.Reason, d.Reported = replay.Reason, replay.Reported
	d.amended = slices.Clone(d.Before)
	j := 0
	for i, old := range d.amended {
		if j == len(a.Reported) {
			break
		}
		r := a.Reported[j]
		if old.Vendor != r.Vendor || old.Model != r.Model {
			continue
		}
		r.Requests += old.Requests - replay.Before[j].Requests
		r.Turns = old.Turns
		d.amended[i] = r
		j++
	}
	if j != len(a.Reported) {
		return lockedDay{}, reject
	}
	return d, nil
}

// Verify and load a specific approval. An amendment leaves the old audit in
// place but inactive until the amendment is undone. Never trust stored_json
// as the source of the original plan or its counters.
func readApproval(ctx context.Context, tx *sql.Tx, p Plan, day lockedDay, id string, inactive bool) (lockedDay, error) {
	var reason, source, stored, reported string
	var orig []byte
	var reverted bool
	err := tx.QueryRowContext(ctx, `SELECT reason,source_key_hash,before_json,stored_json,reported_json,reverted_at IS NOT NULL
	 FROM usage_history_repairs WHERE `+keySQL+" AND repair_id=? FOR UPDATE", p.User, p.Device, day.Tool, day.Date, id).Scan(&reason, &source, &orig, &stored, &reported, &reverted)
	// Decode into a separate allocation so comparisons never alias live rows.
	day.Original = nil
	if err != nil || reverted != inactive || reason != day.Reason || source != day.Source ||
		stored != counters(day.stored()) || reported != counters(day.Reported) ||
		json.Unmarshal(orig, &day.Original) != nil || len(day.Original) != len(day.Before) {
		return lockedDay{}, reject
	}
	// These rows are written by json.Marshal into a text column. Reject
	// missing fields, nulls and duplicate keys in the preserved image.
	canonical, err := json.Marshal(day.Original)
	if err != nil || !bytes.Equal(canonical, orig) {
		return lockedDay{}, reject
	}
	return day, nil
}

func activateParent(ctx context.Context, tx *sql.Tx, p Plan, day lockedDay, parent string, active bool) error {
	set, condition := "UTC_TIMESTAMP()", "IS NULL"
	if active {
		set, condition = "NULL", "IS NOT NULL"
	}
	return one(ctx, tx, "UPDATE usage_history_repairs SET reverted_at="+set+" WHERE "+keySQL+" AND repair_id=? AND reverted_at "+condition, p.User, p.Device, day.Tool, day.Date, parent)
}
