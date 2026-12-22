/* What the popup close functions of shim_popup.c and shim_lifecycle.c need,
 * without the CEF SDK: one popup, and a CEF close that asks its page. */
#include <stdint.h>
#include <stdio.h>
#include <stddef.h>

typedef struct { uint64_t key; int browser_id, opener_handle, closing; void* browser; void* frame; } popup_t;
typedef struct {
  uint64_t token, close_attempt, join_attempt;
  int retired, closing, declined, forced, operator_close;
} shim_lifecycle_browser_t;

static popup_t popup;
static shim_lifecycle_browser_t entry;
static uint64_t shim_lifecycle_attempt, shim_lifecycle_epoch;
static int shim_lifecycle_shell_permitted, declined;
static int refuse_close, asked_as_operator;

int shim_lifecycle_operator_closing(const shim_lifecycle_browser_t* e);
static popup_t* popup_find(int id) { return popup.browser_id == id ? &popup : NULL; }
static popup_t* popup_next(uint64_t after) { return popup.key > after ? &popup : NULL; }
static shim_lifecycle_browser_t* shim_lifecycle_find(uint64_t token) { return entry.token == token ? &entry : NULL; }
static shim_lifecycle_browser_t* shim_lifecycle_find_browser(void* browser) { (void)browser; return &entry; }
static void publish(shim_lifecycle_browser_t* e, int state) { (void)e; (void)state; }
void goCefLifecycleDeclined(unsigned long long epoch, unsigned long long attempt) { (void)epoch; (void)attempt; }
void goCefPopupWindowClose(int opener, int id, int outcome) { (void)opener; (void)id; (void)outcome; }

/* The page's beforeunload comes up inside the close. */
static int shim_lifecycle_close(uint64_t key, uint64_t attempt, int cleanup) {
  (void)key; (void)attempt; (void)cleanup;
  if (refuse_close) return -4;
  entry.closing = 1; entry.declined = 0; entry.close_attempt++;
  asked_as_operator = shim_lifecycle_operator_closing(&entry);
  return 1;
}