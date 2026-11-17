package systemone

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pullProgressPush is the shortest time between two pushes of one download's
// progress. Ollama writes a progress line per chunk, many a second; the Admin
// row that shows the percentage needs a few.
const pullProgressPush = 250 * time.Millisecond

// pullProgressed tells the page that the running download moved, at most once
// per pullProgressPush: the first line after a quiet spell arms one push that
// fires pullProgressPush later, and the page's read then finds the latest
// progress. The push's scope is the download's id, so a view that shows only
// the decision model's status (the Chat menu's Auto rows) can leave it.
func (c *Client) pullProgressed(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.progressPush != nil {
		return
	}
	c.progressPush = time.AfterFunc(pullProgressPush, func() {
		c.mu.Lock()
		c.progressPush = nil
		c.mu.Unlock()
		c.publish(id)
	})
}

// pullMoved tells the page at once that a download started or ended, whether it
// finished or failed: the Admin row stops showing the percentage and the Chat
// menu's Auto rows read the status again.
func (c *Client) pullMoved() { c.publish(seam.StateScopeGlobal) }
