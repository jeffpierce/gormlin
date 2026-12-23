package browser

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// testHookBeforeEntries runs once the folder is open and checked, and before
// its entries are; tests swap the folder there.
var testHookBeforeEntries func()

// listFolder names the entries the page of an opened folder may show: those
// the fs tool's list would read, by the same check. An entry it leaves out is
// logged with its cause and counted, never named on the page.
func (f *Family) listFolder(ctx context.Context, action, url string, opened *os.File) (localfile.Listing, error) {
	path, _, err := tools.FileURLPath(url)
	if err != nil {
		return localfile.Listing{}, err
	}
	folder, verdict, err := tools.OpenLocalFolder(ctx, path)
	if err != nil {
		return localfile.Listing{}, err
	}
	if folder == nil {
		return localfile.Listing{}, refuseFolderPage(ctx, action, verdict)
	}
	defer folder.Close()
	checked, err := folder.Lstat(".")
	if err != nil {
		return localfile.Listing{}, err
	}
	if info, err := opened.Stat(); err != nil || !os.SameFile(checked, info) {
		return localfile.Listing{}, errors.Join(errors.New("the folder was replaced while its page was made"), err)
	}
	if testHookBeforeEntries != nil {
		testHookBeforeEntries()
	}
	entries, err := folder.ReadDir()
	if err != nil {
		return localfile.Listing{}, err
	}
	var listing localfile.Listing
	outside, hidden, unchecked := 0, 0, 0
	var rules tools.WalkRules
	for _, entry := range entries {
		_, verdict, err := folder.CheckChild(entry.Name(), filepath.Join(path, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // gone since the folder was read
		}
		if err != nil {
			verdict = tools.ReadVerdict{PathClass: tools.ReadPathUnresolvable, Rule: tools.ReadRuleBoundary, Cause: err.Error()}
		}
		if !verdict.Allowed {
			if tools.ReadBoundaryFrom(ctx) != nil && err == nil && verdict.Rule != tools.ReadRulePermission {
				outside++
			} else {
				unchecked++
			}
			logDocumentRefusal(ctx, action, "folder_entry", verdict)
			continue
		}
		if !tools.LocalEntryAllowed(ctx, verdict) {
			hidden++
			rules.LeaveOut()
			continue
		}
		listing.Entries = append(listing.Entries, entry)
	}
	var notices []string
	for _, notice := range []string{tools.LeftOutNotice(outside), rules.Notice()} {
		if notice != "" {
			notices = append(notices, notice+".")
		}
	}
	if unchecked > 0 {
		notices = append(notices, fmt.Sprintf("Entries that could not be checked and were left out: %d.", unchecked))
	}
	listing.Notice = strings.Join(notices, " ")
	if listing.Notice != "" {
		slog.InfoContext(ctx, "browser folder entries omitted", "module", FamilyModule, "receipt", true, "operation_id", tools.ExecutionContextFrom(ctx).OperationID, "action", action, "project_boundary", outside, "permission_rules", hidden, "unchecked", unchecked)
	}
	return listing, nil
}

func refuseFolderPage(ctx context.Context, action string, verdict tools.ReadVerdict) error {
	logDocumentRefusal(ctx, action, "folder_page", verdict)
	return newError(CodeDenied, action, "browser "+action+" is refused: "+verdict.RefusalText("browser"), nil)
}
