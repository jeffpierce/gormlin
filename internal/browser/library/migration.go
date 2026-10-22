package library

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 42

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "browser-library", SQL: []string{
		`CREATE TABLE browser_library_tabs (tab_id TEXT PRIMARY KEY, tab_order INTEGER NOT NULL, url TEXT NOT NULL, title TEXT NOT NULL, loading INTEGER NOT NULL, pinned INTEGER NOT NULL)`,
		`CREATE TABLE browser_library_meta (singleton INTEGER PRIMARY KEY CHECK(singleton=1), active_tab_id TEXT NOT NULL)`,
		`INSERT INTO browser_library_meta VALUES(1,'')`,
		`CREATE TABLE browser_library_closed_tabs (close_order INTEGER PRIMARY KEY, tab_id TEXT NOT NULL, url TEXT NOT NULL, title TEXT NOT NULL, loading INTEGER NOT NULL, pinned INTEGER NOT NULL)`,
		`CREATE TABLE browser_library_history (entry_id TEXT PRIMARY KEY, url TEXT NOT NULL, title TEXT NOT NULL, observed_at TEXT NOT NULL)`,
		`CREATE INDEX browser_library_history_observed_at ON browser_library_history(observed_at)`,
		`CREATE TABLE browser_library_bookmarks (bookmark_id TEXT PRIMARY KEY, url TEXT NOT NULL UNIQUE, title TEXT NOT NULL, created_at TEXT NOT NULL)`,
	}}
}

func init() { ledger.Register(Migration()) }
