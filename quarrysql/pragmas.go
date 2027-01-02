package quarrysql

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"math"
)

// JournalMode is where SQLite keeps what it needs to undo a transaction that
// does not commit, which decides whether readers and a writer wait for each
// other (PRAGMA journal_mode). SQLite's off keeps nothing, and quarry undoes
// every write it refuses, so there is no constant for it.
type JournalMode string

const (
	// JournalModeWAL appends each commit to a write-ahead log beside the
	// database: readers and the writer never wait for each other. It is a
	// property of the file, kept across a close and reopen.
	JournalModeWAL JournalMode = "wal"
	// JournalModeDelete copies what a transaction overwrites to a rollback
	// journal, deleted as it commits: SQLite's mode for a new file.
	JournalModeDelete JournalMode = "delete"
	// JournalModeTruncate is JournalModeDelete with the journal's file
	// emptied rather than deleted.
	JournalModeTruncate JournalMode = "truncate"
	// JournalModePersist is JournalModeDelete with the journal's file kept,
	// its header overwritten.
	JournalModePersist JournalMode = "persist"
	// JournalModeMemory keeps the rollback journal in memory: a process that
	// ends in the middle of a transaction very likely leaves the file corrupt.
	JournalModeMemory JournalMode = "memory"
)

// Synchronous is when SQLite waits for the disk, which decides what a commit
// costs and what a power loss can take (PRAGMA synchronous).
type Synchronous string

const (
	// SynchronousOff never waits: a power loss or a crash of the operating
	// system can leave the file corrupt.
	SynchronousOff Synchronous = "off"
	// SynchronousNormal waits only at a checkpoint in WAL mode: a power loss
	// can take the last commits, and leaves the file whole. With a rollback
	// journal it waits at each commit, less often than SynchronousFull.
	SynchronousNormal Synchronous = "normal"
	// SynchronousFull waits at each commit. In WAL mode a power loss then takes
	// no commit; with a rollback journal it can take the last one, depending on
	// the filesystem.
	SynchronousFull Synchronous = "full"
	// SynchronousExtra is SynchronousFull, and waits for the directory too
	// once JournalModeDelete has deleted its journal, so a power loss takes no
	// commit there either.
	SynchronousExtra Synchronous = "extra"
)

// TempStore is where SQLite keeps temporary tables and indexes, a sort too
// large for its memory among them (PRAGMA temp_store).
type TempStore string

const (
	// TempStoreDefault is the driver's own choice: files.
	TempStoreDefault TempStore = "default"
	// TempStoreFile keeps them in files of the system's temporary directory.
	TempStoreFile TempStore = "file"
	// TempStoreMemory keeps them in memory.
	TempStoreMemory TempStore = "memory"
)

// maxMmapSize is the most of a file SQLite maps into memory
// (SQLITE_MAX_MMAP_SIZE): it takes a larger size as this one.
const maxMmapSize = 0x7fff0000

// checkPragmas refuses a setting SQLite has no such value for. SQLite would
// take most of them as another value without an error: a cache size or a
// checkpoint interval past 32 bits is 0 to it.
func (cfg Config) checkPragmas() error {
	switch cfg.JournalMode {
	case "", JournalModeWAL, JournalModeDelete, JournalModeTruncate, JournalModePersist, JournalModeMemory:
	default:
		err := fmt.Errorf("quarrysql: journal_mode: %q: must be wal, delete, truncate, persist or memory", cfg.JournalMode)
		return err
	}
	switch cfg.Synchronous {
	case SynchronousOff, SynchronousNormal, SynchronousFull, SynchronousExtra:
	default:
		err := fmt.Errorf("quarrysql: synchronous: %q: must be off, normal, full or extra", cfg.Synchronous)
		return err
	}
	switch cfg.TempStore {
	case TempStoreDefault, TempStoreFile, TempStoreMemory:
	default:
		err := fmt.Errorf("quarrysql: temp_store: %q: must be default, file or memory", cfg.TempStore)
		return err
	}
	if cfg.CacheSize < math.MinInt32 || cfg.CacheSize > math.MaxInt32 {
		err := fmt.Errorf("quarrysql: cache_size: %d: must fit in 32 bits", cfg.CacheSize)
		return err
	}
	if cfg.MmapSize < 0 || cfg.MmapSize > maxMmapSize {
		err := fmt.Errorf("quarrysql: mmap_size: %d: must be from 0 to %d, the most SQLite maps", cfg.MmapSize, maxMmapSize)
		return err
	}
	if cfg.WALAutocheckpoint > math.MaxInt32 {
		err := fmt.Errorf("quarrysql: wal_autocheckpoint: %d: must fit in 32 bits", cfg.WALAutocheckpoint)
		return err
	}
	return nil
}

// connectionPragma is a statement that sets on a connection what Open sets.
type connectionPragma struct {
	statement string
	// reports is what the statement answers once it took effect, where
	// SQLite can leave the setting as it was without an error; "" where it
	// cannot.
	reports string
}

// connectionPragmas are the statements that set what Open sets on a
// connection, a reader's writing nothing. A Connector runs them once the
// driver has applied the DSN, whose parameters therefore override none.
func (cfg Config) connectionPragmas(reader bool) []connectionPragma {
	// First, since each statement after it can wait for a lock.
	pragmas := []connectionPragma{
		{statement: fmt.Sprintf("PRAGMA busy_timeout = %d", cfg.busyWait().Milliseconds())},
	}
	// Unset, a file keeps its mode: naming SQLite's default would turn one in
	// WAL mode back.
	if cfg.JournalMode != "" {
		pragmas = append(pragmas, connectionPragma{
			statement: fmt.Sprintf("PRAGMA journal_mode = %s", cfg.JournalMode),
			reports:   string(cfg.JournalMode),
		})
	}
	pragmas = append(pragmas,
		connectionPragma{statement: fmt.Sprintf("PRAGMA synchronous = %s", cfg.Synchronous)},
		connectionPragma{statement: fmt.Sprintf("PRAGMA cache_size = %d", cfg.CacheSize)},
		connectionPragma{statement: fmt.Sprintf("PRAGMA mmap_size = %d", cfg.MmapSize)},
		connectionPragma{statement: fmt.Sprintf("PRAGMA temp_store = %s", cfg.TempStore)},
		connectionPragma{statement: fmt.Sprintf("PRAGMA wal_autocheckpoint = %d", cfg.checkpointPages())},
		connectionPragma{statement: fmt.Sprintf("PRAGMA journal_size_limit = %d", cfg.JournalSizeLimit)},
		connectionPragma{statement: fmt.Sprintf("PRAGMA foreign_keys = %t", !cfg.NoForeignKeys)},
		connectionPragma{statement: fmt.Sprintf("PRAGMA query_only = %t", reader)},
	)
	return pragmas
}

// checkpointPages is how many pages the write-ahead log holds before a commit
// checkpoints it: cfg's interval, 0 for never where it is negative.
func (cfg Config) checkpointPages() int {
	pages := max(cfg.WALAutocheckpoint, 0)
	return pages
}

// set runs p on conn, and refuses a setting SQLite left as it was.
func (p connectionPragma) set(ctx context.Context, conn driverConn) error {
	if p.reports == "" {
		_, err := conn.ExecContext(ctx, p.statement, nil)
		if err != nil {
			err = fmt.Errorf("quarrysql: setting up a connection: %s: %w", p.statement, err)
			return err
		}
		return nil
	}
	got, err := p.answer(ctx, conn)
	if err != nil {
		err = fmt.Errorf("quarrysql: setting up a connection: %s: %w", p.statement, err)
		return err
	}
	if got != p.reports {
		err = fmt.Errorf("quarrysql: setting up a connection: %s: SQLite keeps this database in %s", p.statement, got)
		return err
	}
	return nil
}

// answer runs p on conn and is the text of its one row.
func (p connectionPragma) answer(ctx context.Context, conn driverConn) (string, error) {
	rows, err := conn.QueryContext(ctx, p.statement, nil)
	if err != nil {
		return "", err
	}
	row := make([]driver.Value, len(rows.Columns()))
	err = rows.Next(row)
	if errors.Is(err, io.EOF) {
		err = errors.New("no answer")
	}
	closeErr := rows.Close()
	err = errors.Join(err, closeErr)
	if err != nil {
		return "", err
	}
	text := fmt.Sprint(row[0])
	return text, nil
}
