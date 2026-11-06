//go:build darwin

package safestorage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// legacyCounts is what a fresh key leaves unreadable in a root whose browser
// data predates per-root items: its encrypted cookie rows and saved logins.
// A count that could not be read is -1 and cause says why.
type legacyCounts struct {
	cookies, logins int
	cause           string
}

// countLegacyStore reads the counts with macOS's own sqlite3, read-only and
// before CEF opens the databases. Only counts are read, never a value.
func countLegacyStore(root string) legacyCounts {
	var c legacyCounts
	var causes []string
	add := func(total *int, rel, query string) {
		n, err := countRows(filepath.Join(root, filepath.FromSlash(rel)), query)
		if err != nil {
			*total = -1
			causes = append(causes, err.Error())
		} else if *total >= 0 {
			*total += n
		}
	}
	const cookieRows = "select count(*) from cookies where length(encrypted_value) > 0"
	add(&c.cookies, "browser/Cookies", cookieRows)
	add(&c.cookies, "cef-shell/Cookies", cookieRows)
	add(&c.logins, "browser/Login Data", "select count(*) from logins where length(password_value) > 0")
	c.cause = strings.Join(causes, "; ")
	return c
}

func countRows(db, query string) (int, error) {
	if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := procspawn.CommandContext(ctx, "/usr/bin/sqlite3", "-readonly", db, query).Output()
	if err != nil {
		return 0, fmt.Errorf("count %s: %v", filepath.Base(db), err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("count %s: unexpected output", filepath.Base(db))
	}
	return n, nil
}
