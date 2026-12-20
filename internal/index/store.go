// Package index is a local performance cache for parsed usage events.
//
// The source of truth remains agent data → adapter → normalized events.
// This package stores file identity and already-normalized events so a later
// scan can skip bytes that have not changed. It is not a second adapter and
// does not implement token accounting.
//
// File identity (path, size, mtime, inode) is a best-effort cache key, not a
// cryptographic content hash. A same-size in-place rewrite that restores the
// old mtime can replay stale blobs until rebuild.
//
// Incremental JSONL stores the last consumed byte offset, which may be behind
// Size when the file ends on an incomplete line. The next scan resumes there.
//
// Tables:
//
//	meta        schema version
//	files       path, size, mtime, inode, offset (bytes consumed, not EOF)
//	blobs       gob-encoded normalized events and turns
//
// Wipe (wheretoken rebuild) deletes this cache database only. Confirmed usage
// lives in the durable ledger, which is a different file. Only recognized prior
// cache schemas can be migrated.
package index

import (
	"bytes"
	"database/sql"
	"encoding/gob"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/rainhuang0220/whereToken/internal/adapter"
	"github.com/rainhuang0220/whereToken/internal/event"

	_ "modernc.org/sqlite"
)

const (
	ModeFull        = "full"
	ModeIncremental = "incremental"
	ModeUnchanged   = "unchanged"
	// schema 2: wipe caches written by the first OpenClaw parser, which stored
	// empty event blobs for unchanged session JSONL.
	schemaVersion = 2
)

type ParseFunc func(*os.File) (evs []event.UsageEvent, turns []event.TurnEvent, consumed int64, err error)

// FactCommitter persists normalized usage before the scan checkpoint moves.
// CommitUsage must return an error when the facts were not stored. put then
// leaves the file row unchanged so the next scan parses those bytes again.
type FactCommitter interface {
	CommitUsage(events []event.UsageEvent) error
}

type Store struct {
	db    *sql.DB
	mu    sync.Mutex
	facts FactCommitter
}

type fileRow struct {
	Size, Mtime, Inode, Offset int64
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, PathFree(err)
	}
	info, err := os.Stat(path)
	create := os.IsNotExist(err)
	if create {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return nil, errUnsafe
		}
		if err := noSidecars(path); err != nil {
			return nil, err
		}
	} else if err != nil || !info.Mode().IsRegular() || checkIndexSidecars(path) != nil {
		return nil, errUnsafe
	}
	db, err := sql.Open("sqlite", adapter.SQLiteURI(path, "mode=rwc"))
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(create); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// OpenReadOnly opens an existing scan cache without migrations or any write.
// Interactive reports use this to read the last completed scan while a
// background refresh may be scanning independently.
func OpenReadOnly(path string) (*Store, error) {
	db, err := sql.Open("sqlite", adapter.SQLiteURI(path, "mode=ro"))
	if err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err == nil {
		var version string
		version, err = identify(tx, false)
		_ = tx.Rollback()
		if version != fmt.Sprint(schemaVersion) {
			err = errUnsafe
		}
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Wipe deletes the index database so the next scan rebuilds from agent data.
func Wipe(path string) error { return WipeAfter(path, nil) }

// WipeAfter calls preserve on the validated, read-only index before removal.
// The caller holds the scan lock. A failed preservation leaves the old file.
func WipeAfter(path string, preserve func(*Store) error) error {
	if err := noSidecars(path); err != nil {
		return err
	}
	before, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !before.Mode().IsRegular() {
		return errUnsafe
	}
	st, err := OpenReadOnly(path)
	if err != nil {
		return errUnsafe
	}
	if preserve != nil {
		if err := preserve(st); err != nil {
			_ = st.Close()
			return err
		}
	}
	if err := st.Close(); err != nil {
		return errUnsafe
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) || noSidecars(path) != nil {
		return errUnsafe
	}
	return PathFree(os.Remove(path))
}

func PathFor(home adapter.Home) string {
	if v := os.Getenv("WHERETOKEN_INDEX"); v != "" {
		return v
	}
	return filepath.Join(home.DotDir("cache"), "wheretoken", "index.v1.db")
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate(create bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	got, err := identify(tx, create)
	if err != nil {
		return err
	}
	if got == "" {
		if _, err := tx.Exec(schemaSQL); err != nil {
			return err
		}
	} else if got == "1" {
		if _, err := tx.Exec("DELETE FROM blobs; DELETE FROM files"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO meta(key,value) VALUES('kind','wheretoken-index')"); err != nil {
		return err
	}
	if got != fmt.Sprint(schemaVersion) {
		if _, err := tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES('schema',?)", fmt.Sprint(schemaVersion)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadOrParse replays cached events when the file is unchanged, parses only
// newly appended bytes when the file grew, and fully reparses on truncate or
// replacement (size shrink or inode change).
func (s *Store) LoadOrParse(source, path string, parse ParseFunc) ([]event.UsageEvent, []event.TurnEvent, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(source, path, parse, true)
}

// LoadOrReplay is for parsers that cannot resume from a byte offset (cumulative
// Codex rollouts, SQLite). Unchanged files replay the cache; any change is a
// full parse. Replay stores Size as the offset because the whole file is the unit.
func (s *Store) LoadOrReplay(source, path string, parse ParseFunc) ([]event.UsageEvent, []event.TurnEvent, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(source, path, parse, false)
}

func (s *Store) load(source, path string, parse ParseFunc, incremental bool) ([]event.UsageEvent, []event.TurnEvent, string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, ModeFull, fmt.Errorf("stat: %w", PathFree(err))
	}
	cur := identOf(path, st)
	prev, ok, err := s.getFile(path)
	if err != nil {
		return nil, nil, ModeFull, err
	}
	mode := decide(prev, ok, cur)
	// WAL writes can change message rows without touching the main file.
	// Re-read active databases, including when WAL size is reused.
	if !incremental && (source == "opencode" || source == "minimax" || source == "cursor" || source == "zcode" || source == "kilo" && strings.HasSuffix(path, ".db")) {
		if wal, err := os.Stat(path + "-wal"); err == nil && wal.Size() > 0 || err != nil && !os.IsNotExist(err) {
			mode = ModeFull
		}
	}
	if mode == ModeIncremental && !incremental {
		mode = ModeFull
	}
	// Older Grok checkpoints only have turn totals. Refresh the call count
	// once, including the unchanged prefix of an appended file. A failed
	// upgrade must still emit the last successful checkpoint.
	if source == "grok" && (mode == ModeUnchanged || mode == ModeIncremental) {
		old, turns, readErr := s.getBlobs(path)
		if readErr == nil && len(old) > 0 && old[0].GrokCalls == 0 {
			fresh, newTurns, mode, parseErr := s.full(source, path, cur, parse, false)
			if parseErr != nil {
				return old, turns, mode, parseErr
			}
			return fresh, newTurns, mode, nil
		}
	}
	switch mode {
	case ModeUnchanged:
		evs, turns, err := s.getBlobs(path)
		if err != nil {
			return s.full(source, path, cur, parse, !incremental)
		}
		// Old Codex blobs lack the counters needed to prove a correction.
		// Only reparse live files. Missing rollouts retain their old usage.
		if source == "codex" && len(evs) > 0 && (evs[0].Codex == nil || evs[0].Codex.Format < event.CodexFormat) {
			fresh, newTurns, mode, err := s.full(source, path, cur, parse, true)
			if err != nil {
				return evs, turns, mode, err
			}
			return fresh, newTurns, mode, nil
		}
		note(source, ModeUnchanged, 0)
		return evs, turns, ModeUnchanged, nil
	case ModeIncremental:
		oldE, oldT, err := s.getBlobs(path)
		if err != nil {
			return s.full(source, path, cur, parse, false)
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, ModeFull, fmt.Errorf("open: %w", PathFree(err))
		}
		if _, err := f.Seek(prev.Offset, 0); err != nil {
			f.Close()
			return s.full(source, path, cur, parse, false)
		}
		newE, newT, consumed, err := parse(f)
		f.Close()
		if err != nil {
			note(source, ModeIncremental, 0)
			return oldE, oldT, ModeIncremental, err
		}
		allE := append(append([]event.UsageEvent(nil), oldE...), newE...)
		allT := append(append([]event.TurnEvent(nil), oldT...), newT...)
		if err := s.put(path, cur, consumed, allE, allT); err != nil {
			return allE, allT, ModeIncremental, err
		}
		note(source, ModeIncremental, len(newE)+len(newT))
		return allE, allT, ModeIncremental, nil
	default:
		return s.full(source, path, cur, parse, !incremental)
	}
}

func (s *Store) full(source, path string, cur fileRow, parse ParseFunc, replay bool) ([]event.UsageEvent, []event.TurnEvent, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, ModeFull, fmt.Errorf("open: %w", PathFree(err))
	}
	evs, turns, consumed, err := parse(f)
	f.Close()
	if err != nil {
		if replay && (source == "opencode" || source == "kilo" || source == "cline" || source == "roo") {
			if cached, ct, readErr := s.getBlobs(path); readErr == nil && (len(cached) > 0 || len(ct) > 0) {
				return cached, ct, ModeFull, err
			}
		}
		return evs, turns, ModeFull, err
	}
	offset := consumed
	if replay {
		offset = cur.Size
	}
	if err := s.put(path, cur, offset, evs, turns); err != nil {
		return evs, turns, ModeFull, err
	}
	note(source, ModeFull, len(evs)+len(turns))
	return evs, turns, ModeFull, nil
}

func decide(prev fileRow, ok bool, cur fileRow) string {
	if !ok {
		return ModeFull
	}
	if cur.Size < prev.Size {
		return ModeFull
	}
	if prev.Inode != 0 && cur.Inode != 0 && prev.Inode != cur.Inode {
		return ModeFull
	}
	if cur.Size == prev.Size && cur.Mtime == prev.Mtime && cur.Inode == prev.Inode {
		return ModeUnchanged
	}
	// Same length + new mtime is a rewrite, even if a pending incomplete
	// tail left offset behind EOF. Incremental would keep a stale prefix.
	if cur.Size == prev.Size && cur.Mtime != prev.Mtime {
		return ModeFull
	}
	if cur.Size > prev.Offset {
		return ModeIncremental
	}
	return ModeFull
}

func (s *Store) getFile(path string) (fileRow, bool, error) {
	var r fileRow
	err := s.db.QueryRow(`SELECT size, mtime, inode, offset FROM files WHERE path = ?`, path).
		Scan(&r.Size, &r.Mtime, &r.Inode, &r.Offset)
	if err == sql.ErrNoRows {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	return r, true, nil
}

func (s *Store) getBlobs(path string) ([]event.UsageEvent, []event.TurnEvent, error) {
	var evB, tnB []byte
	err := s.db.QueryRow(`SELECT events, turns FROM blobs WHERE path = ?`, path).Scan(&evB, &tnB)
	if err != nil {
		return nil, nil, err
	}
	var evs []event.UsageEvent
	var turns []event.TurnEvent
	if len(evB) == 0 {
		return nil, nil, fmt.Errorf("empty events blob")
	}
	if err := gob.NewDecoder(bytes.NewReader(evB)).Decode(&evs); err != nil {
		return nil, nil, err
	}
	if err := gob.NewDecoder(bytes.NewReader(tnB)).Decode(&turns); err != nil && len(tnB) > 0 {
		return nil, nil, err
	}
	return evs, turns, nil
}

func (s *Store) Offset(path string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok, err := s.getFile(path)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, sql.ErrNoRows
	}
	return r.Offset, nil
}

// SetFacts attaches the durable ledger. The ledger commit runs before the
// cache checkpoint. SetFacts is not safe to call while a parse holds the
// store lock.
func (s *Store) SetFacts(c FactCommitter) {
	s.mu.Lock()
	s.facts = c
	s.mu.Unlock()
}

// BackupTo writes a consistent snapshot with VACUUM INTO. dest must not exist.
// The error text does not include dest.
func (s *Store) BackupTo(dest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("index backup failed")
	}
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("index backup failed")
	}
	q := strings.ReplaceAll(dest, "'", "''")
	if _, err := s.db.Exec(`VACUUM INTO '` + q + `'`); err != nil {
		return fmt.Errorf("index backup failed")
	}
	return nil
}

// ExportCached returns normalized per-file cache checkpoints, including
// turns. The index has no global full-scan commit marker. It does not stat
// or reparse sources, touch credentials, or mutate the cache; label it cached.
// A corrupt blob increments gaps; consumers must fail closed on nonzero gaps.
func (s *Store) ExportCached(skip func(string) bool) ([]event.UsageEvent, []event.TurnEvent, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT path, events, turns FROM blobs ORDER BY rowid DESC`)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	var events []event.UsageEvent
	var turns []event.TurnEvent
	gaps := 0
	seen := rolloutCheckpoints{}
	for rows.Next() {
		var path string
		// A single provider checkpoint can be tens of MiB. Decode before
		// Next releases the driver buffer, avoiding a second full blob copy.
		var eb, tb sql.RawBytes
		if err := rows.Scan(&path, &eb, &tb); err != nil {
			return nil, nil, gaps, err
		}
		if skip != nil && skip(path) {
			continue
		}
		evs, ts, err := decodeBlob(eb, tb)
		if err != nil {
			gaps++
			continue
		}
		if seen.superseded(path, evs, ts) {
			continue
		}
		events = append(events, evs...)
		turns = append(turns, ts...)
	}
	return events, turns, gaps, rows.Err()
}

// ExportUsage returns every cached usage event, including files that are no
// longer on disk. A blob that cannot be decoded increments gaps and is
// skipped. The missing tokens are not invented.
func (s *Store) ExportUsage(skip func(string) bool) ([]event.UsageEvent, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT path, events FROM blobs ORDER BY rowid DESC`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []event.UsageEvent
	gaps := 0
	seen := rolloutCheckpoints{}
	for rows.Next() {
		var path string
		var evB []byte
		if err := rows.Scan(&path, &evB); err != nil {
			return nil, gaps, err
		}
		if skip != nil && skip(path) {
			continue
		}
		if len(evB) == 0 {
			gaps++
			continue
		}
		var evs []event.UsageEvent
		if err := gob.NewDecoder(bytes.NewReader(evB)).Decode(&evs); err != nil {
			gaps++
			continue
		}
		if seen.superseded(path, evs, nil) {
			continue
		}
		out = append(out, evs...)
	}
	return out, gaps, rows.Err()
}

func (s *Store) put(path string, cur fileRow, offset int64, evs []event.UsageEvent, turns []event.TurnEvent) error {
	if evs == nil {
		evs = []event.UsageEvent{}
	}
	if turns == nil {
		turns = []event.TurnEvent{}
	}
	var eb, tb bytes.Buffer
	if err := gob.NewEncoder(&eb).Encode(evs); err != nil {
		return err
	}
	if err := gob.NewEncoder(&tb).Encode(turns); err != nil {
		return err
	}
	// Facts commit before the checkpoint transaction starts. A crash in
	// between leaves the facts in place and the checkpoint behind, so the
	// next scan parses again and inserts with OR IGNORE.
	if s.facts != nil && len(evs) > 0 {
		if err := s.facts.CommitUsage(evs); err != nil {
			return err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if offset < 0 || offset > cur.Size {
		offset = cur.Size
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO files(path,size,mtime,inode,offset) VALUES(?,?,?,?,?)`,
		path, cur.Size, cur.Mtime, cur.Inode, offset); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO blobs(path,events,turns) VALUES(?,?,?)`,
		path, eb.Bytes(), tb.Bytes()); err != nil {
		return err
	}
	return tx.Commit()
}

func identOf(path string, st os.FileInfo) fileRow {
	return fileRow{
		Size:   st.Size(),
		Mtime:  st.ModTime().UnixNano(),
		Inode:  inodeOf(st),
		Offset: st.Size(),
	}
}
