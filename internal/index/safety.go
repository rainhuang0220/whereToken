package index

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var errUnsafe = errors.New("refusing unrecognized or unsafe scan index")
var sidecars = []string{"-wal", "-shm", "-journal"}

// CheckPaths checks both databases and the files SQLite can create beside
// them. Compare existing inodes as well as future files under aliased parents.
func CheckPaths(indexPath, ledgerPath string) error {
	type file struct {
		path string
		info os.FileInfo
	}
	resolve := func(p string) ([]file, error) {
		if p == "" {
			return nil, errUnsafe
		}
		real, err := canonicalPath(p)
		if err != nil {
			return nil, errUnsafe
		}
		paths := []string{p}
		for _, suffix := range sidecars {
			paths = append(paths, p+suffix)
			if real != p {
				paths = append(paths, real+suffix)
			}
		}
		var files []file
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil && !os.IsNotExist(err) {
				return nil, errUnsafe
			}
			name, err := canonicalPath(path)
			if err != nil {
				return nil, errUnsafe
			}
			if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
				name = strings.ToLower(name)
			}
			files = append(files, file{name, info})
		}
		return files, nil
	}
	a, err := resolve(indexPath)
	if err != nil {
		return err
	}
	b, err := resolve(ledgerPath)
	if err != nil {
		return err
	}
	for _, x := range a {
		for _, y := range b {
			if x.path == y.path || x.info != nil && y.info != nil && os.SameFile(x.info, y.info) {
				return errors.New("scan index and ledger paths overlap")
			}
		}
	}
	return nil
}

func canonicalPath(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	tail := ""
	for {
		_, err := os.Lstat(p)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || p == filepath.Dir(p) {
			return "", err
		}
		tail = filepath.Join(filepath.Base(p), tail)
		p = filepath.Dir(p)
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return filepath.Join(p, tail), nil
}

const schemaSQL = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE files (
  path TEXT PRIMARY KEY,
  size INTEGER NOT NULL,
  mtime INTEGER NOT NULL,
  inode INTEGER NOT NULL,
  offset INTEGER NOT NULL
);
CREATE TABLE blobs (
  path TEXT PRIMARY KEY,
  events BLOB NOT NULL,
  turns BLOB NOT NULL
);
`

// Legacy indexes predate the kind marker. Only accept the exact known schema,
// including the absence of unrelated user tables, triggers, views and indexes.
func identify(tx *sql.Tx, create bool) (string, error) {
	var appID int
	if err := tx.QueryRow("PRAGMA application_id").Scan(&appID); err != nil || appID != 0 {
		return "", errUnsafe
	}
	normalize := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	expected := map[string]bool{}
	for _, s := range strings.Split(schemaSQL, ";") {
		if k := normalize(s); k != "" {
			expected[k] = true
		}
	}
	rows, err := tx.Query("SELECT sql FROM sqlite_master WHERE sql IS NOT NULL")
	if err != nil {
		return "", errUnsafe
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if rows.Scan(&s) != nil || !expected[normalize(s)] {
			return "", errUnsafe
		}
		delete(expected, normalize(s))
	}
	if rows.Err() != nil {
		return "", errUnsafe
	}
	if create && len(expected) == 3 {
		return "", nil
	}
	if len(expected) != 0 {
		return "", errUnsafe
	}
	var schema, kind string
	var count int
	if err := tx.QueryRow(`SELECT count(*),max(CASE WHEN key='schema' THEN value END),
 COALESCE(max(CASE WHEN key='kind' THEN value END),'') FROM meta`).Scan(&count, &schema, &kind); err != nil {
		return "", errUnsafe
	}
	if !(count == 1 && kind == "" || count == 2 && kind == "wheretoken-index") || schema != "1" && schema != "2" {
		return "", errUnsafe
	}
	return schema, nil
}

// SQLite owns its journal lifecycle. A rebuild cannot establish ownership
// of an arbitrary sibling by filename, so never unlink sidecars directly.
func noSidecars(path string) error {
	for _, suffix := range sidecars {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return errUnsafe
		}
	}
	return nil
}

// SQLite can unlink a journal or WAL before the first query. This cache
// uses DELETE journaling. Only allow recovery of a recognized SQLite rollback
// journal. Never offer arbitrary sibling files to a read/write connection.
func checkIndexSidecars(path string) error {
	real, err := canonicalPath(path)
	if err != nil {
		return errUnsafe
	}
	for _, base := range []string{path, real} {
		for _, suffix := range sidecars {
			name := base + suffix
			info, err := os.Lstat(name)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || suffix != "-journal" || !info.Mode().IsRegular() || info.Size() < 512 {
				return errUnsafe
			}
			f, err := os.Open(name)
			if err != nil {
				return errUnsafe
			}
			var header [28]byte
			_, err = io.ReadFull(f, header[:])
			f.Close()
			// The first eight bytes are the rollback journal magic or zero
			// before SQLite completes the journal's initial sync.
			magic := binary.BigEndian.Uint64(header[:8])
			pageSize := binary.BigEndian.Uint32(header[24:])
			if err != nil || (magic != 0 && magic != 0xd9d505f920a163d7) || pageSize < 512 || pageSize > 65536 || pageSize&(pageSize-1) != 0 {
				return errUnsafe
			}
		}
		if real == path {
			break
		}
	}
	return nil
}
