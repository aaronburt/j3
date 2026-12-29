package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Backups are whole copies of the database in the data directory, one a day.
// They cover a damaged database or a mistaken delete, not the loss of the disk.
const (
	backupDirName = "backups"
	backupPattern = "jammy-????-??-??.db"
	backupsKept   = 7
	dbName        = "jammy.db"
)

// DailyBackup copies the database into dataDir's backup folder, unless there is
// already a copy for now's day (in UTC), and removes all but the newest.
func (s *Store) DailyBackup(ctx context.Context, dataDir string, now time.Time) error {
	dir := filepath.Join(dataDir, backupDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "jammy-"+now.UTC().Format(time.DateOnly)+".db")
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Written aside, so that a copy cut short is never taken for a backup.
	tmp := path + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	defer os.Remove(tmp)
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	if err := syncFile(tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	// Only now that there is a new one.
	names, err := Backups(dataDir)
	if err != nil {
		return err
	}
	for _, name := range names[min(len(names), backupsKept):] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// Backups lists the backups' file names, newest first.
func Backups(dataDir string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dataDir, backupDirName, backupPattern))
	if err != nil {
		return nil, err
	}
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	slices.Sort(names)
	slices.Reverse(names)
	return names, nil
}

// Restore puts the named backup in place of the database, which is kept beside
// it as jammy.db.before-restore. Core must not be running.
func Restore(dataDir, name string) error {
	names, err := Backups(dataDir)
	if err != nil {
		return err
	}
	if !slices.Contains(names, name) {
		return fmt.Errorf("no backup called %q", name)
	}
	src := filepath.Join(dataDir, backupDirName, name)
	if err := checkDatabase(src); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	live := filepath.Join(dataDir, dbName)
	tmp := live + ".restoring"
	defer os.Remove(tmp)
	if err := copyFile(src, tmp); err != nil {
		return err
	}
	// The write-ahead log goes with the database it belongs to: left in place,
	// SQLite would apply it to the restored one.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		old := live + ".before-restore" + suffix
		if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Rename(live+suffix, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Rename(tmp, live)
}

func checkDatabase(path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("damaged: %s", result)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
