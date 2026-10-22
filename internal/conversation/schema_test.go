package conversation

import (
	"database/sql"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrationSQLCreatesConversationSchema(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "conversation.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	for i, statement := range migrationSQL {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("migration statement %d failed: %v\n%s", i, err, statement)
		}
	}

	tables := readSchemaObjects(t, db, "table", "sqlite_%")
	wantTables := []string{"conversation_heads", "conversations", "messages", "operations", "receipts"}
	if got := sortedKeys(tables); !equalStrings(got, wantTables) {
		t.Fatalf("tables = %v, want %v", got, wantTables)
	}

	wantTableFragments := map[string][]string{
		"conversations": {
			"conversation_id TEXT PRIMARY KEY",
			"standing_agent_id TEXT NOT NULL",
			"created_at TEXT NOT NULL",
		},
		"conversation_heads": {
			"conversation_id TEXT NOT NULL REFERENCES conversations",
			"head_id TEXT NOT NULL",
			"generation INTEGER NOT NULL",
			"committed_at TEXT NOT NULL",
			"message_id TEXT NULL",
			"UNIQUE (conversation_id, generation)",
		},
		"messages": {
			"message_id TEXT PRIMARY KEY",
			"conversation_id TEXT NOT NULL REFERENCES conversations",
			"generation INTEGER NOT NULL",
			"role TEXT NOT NULL",
			"content_json TEXT NOT NULL",
			"created_at TEXT NOT NULL",
		},
		"operations": {
			"operation_id TEXT PRIMARY KEY",
			"command_id TEXT NOT NULL UNIQUE",
			"conversation_id TEXT NOT NULL REFERENCES conversations",
			"message_id TEXT NULL",
			"state TEXT NOT NULL",
			"accepted_at TEXT NOT NULL",
			"terminal_at TEXT NULL",
			"config_revision INTEGER NOT NULL",
		},
		"receipts": {
			"receipt_id TEXT PRIMARY KEY",
			"operation_id TEXT NOT NULL REFERENCES operations",
			"receipt_json TEXT NOT NULL",
			"outcome TEXT NOT NULL",
			"created_at TEXT NOT NULL",
		},
	}
	for table, fragments := range wantTableFragments {
		ddl := normalizeSQL(tables[table])
		for _, fragment := range fragments {
			if want := normalizeSQL(fragment); !strings.Contains(ddl, want) {
				t.Errorf("%s DDL does not contain %q: %s", table, want, ddl)
			}
		}
	}

	indexes := readSchemaObjects(t, db, "index", "sqlite_%")
	wantIndexes := map[string]string{
		"conversation_heads_conversation_idx":  "ON conversation_heads (conversation_id)",
		"messages_conversation_generation_idx": "ON messages (conversation_id, generation)",
	}
	for name, fragment := range wantIndexes {
		ddl, ok := indexes[name]
		if !ok {
			t.Errorf("missing index %q", name)
			continue
		}
		if want := normalizeSQL(fragment); !strings.Contains(normalizeSQL(ddl), want) {
			t.Errorf("index %s DDL does not contain %q: %s", name, want, ddl)
		}
	}

	wantForeignKeys := map[string]foreignKey{
		"conversation_heads": {parent: "conversations", from: "conversation_id", to: "conversation_id"},
		"messages":           {parent: "conversations", from: "conversation_id", to: "conversation_id"},
		"operations":         {parent: "conversations", from: "conversation_id", to: "conversation_id"},
		"receipts":           {parent: "operations", from: "operation_id", to: "operation_id"},
	}
	for table, want := range wantForeignKeys {
		if !hasForeignKey(t, db, table, want) {
			t.Errorf("%s is missing foreign key %+v", table, want)
		}
	}

	t.Logf("tables=%v indexes=%v uniques=[conversation_heads(conversation_id,generation) operations(command_id)] foreign_keys=%v", wantTables, sortedKeys(indexes), wantForeignKeys)
}

type foreignKey struct {
	parent string
	from   string
	to     string
}

func hasForeignKey(t *testing.T, db *sql.DB, table string, want foreignKey) bool {
	t.Helper()
	rows, err := db.Query("PRAGMA foreign_key_list(" + table + ")")
	if err != nil {
		t.Fatalf("foreign keys for %s: %v", table, err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, sequence int
		var got foreignKey
		var onUpdate, onDelete, match string
		if err := rows.Scan(&id, &sequence, &got.parent, &got.from, &got.to, &onUpdate, &onDelete, &match); err != nil {
			t.Fatalf("scan foreign key for %s: %v", table, err)
		}
		if got == want {
			return true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate foreign keys for %s: %v", table, err)
	}
	return false
}

func readSchemaObjects(t *testing.T, db *sql.DB, objectType, excludedName string) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT name, sql
		FROM sqlite_master
		WHERE type = ? AND name NOT LIKE ?`, objectType, excludedName)
	if err != nil {
		t.Fatalf("read sqlite_master %s: %v", objectType, err)
	}
	defer rows.Close()

	objects := make(map[string]string)
	for rows.Next() {
		var name, ddl string
		if err := rows.Scan(&name, &ddl); err != nil {
			t.Fatalf("scan sqlite_master %s: %v", objectType, err)
		}
		objects[name] = ddl
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sqlite_master %s: %v", objectType, err)
	}
	return objects
}

func normalizeSQL(sql string) string {
	return strings.Join(strings.Fields(strings.ToUpper(sql)), " ")
}

func sortedKeys(objects map[string]string) []string {
	keys := make([]string, 0, len(objects))
	for key := range objects {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
