package browser

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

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
	boundary := tools.ReadBoundaryFrom(ctx)
	path, _, err := tools.FileURLPath(url)
	if err != nil {
		return localfile.Listing{}, err
	}
	verdict := boundary.Check(path)
	if !verdict.Allowed {
		return localfile.Listing{}, refuseFolderPage(ctx, action, verdict)
	}
	folder, verdict, err := boundary.OpenDir(verdict, path)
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
	left := 0
	for _, entry := range entries {
		_, verdict, err := folder.CheckChild(entry.Name(), filepath.Join(path, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // gone since the folder was read
		}
		if err != nil {
			verdict = tools.ReadVerdict{PathClass: tools.ReadPathUnresolvable, Rule: tools.ReadRuleBoundary, Cause: err.Error()}
		}
		if !verdict.Allowed {
			left++
			logDocumentRefusal(ctx, action, "folder_entry", verdict)
			continue
		}
		listing.Entries = append(listing.Entries, entry)
	}
	if listing.Notice = tools.LeftOutNotice(left); listing.Notice != "" {
		listing.Notice += "."
	}
	return listing, nil
}

func refuseFolderPage(ctx context.Context, action string, verdict tools.ReadVerdict) error {
	logDocumentRefusal(ctx, action, "folder_page", verdict)
	return newError(CodeDenied, action, "browser "+action+" is refused: "+verdict.RefusalText("browser"), nil)
}
