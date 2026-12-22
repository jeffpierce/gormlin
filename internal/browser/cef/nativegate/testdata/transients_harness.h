/* Real windows, off the screen. Only their ownership is under test, so the
 * capture call reports what the test asks for. */
static int capture_works = 1;
static char receipts[8192];

void goCefSecureSurfaceReceipt(char* s, char* c, char* e, uint64_t g, int id, int err) {
  (void)s; (void)g; (void)id; (void)err;
  size_t n = strlen(receipts);
  snprintf(receipts + n, sizeof(receipts) - n, "%s/%s;", c, e);
}
int shim_secure_capture_apply(HWND w, DWORD* affinity, DWORD* error) {
  (void)w;
  *error = 0;
  *affinity = capture_works ? SHIM_WDA_EXCLUDEFROMCAPTURE : 0;
  return capture_works;
}
int shim_window_native_hide(uintptr_t h) {
  ShowWindow((HWND)h, SW_HIDE);
  return !IsWindowVisible((HWND)h);
}

static int failed;
#define EXPECT(cond, what) do { if (!(cond)) { printf("FAIL %s [%s]\n", what, receipts); failed = 1; } receipts[0] = 0; } while (0)

static HWND window_at(DWORD style, HWND parent) {
  return CreateWindowExW(WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE, L"STATIC", L"", style,
                         (style & WS_CHILD) ? 0 : -30000, 0, 50, 50, parent, NULL, GetModuleHandleW(NULL), NULL);
}
/* The profile a new top-level window is guarded for, 0 when left alone. */
static uint64_t made_for(HWND owner) {
  HWND w = window_at(WS_POPUP, owner);
  uint64_t profile = (uintptr_t)GetPropW(w, profile_property);
  DestroyWindow(w);
  return profile;
}
static int shows(HWND owner) {
  HWND w = window_at(WS_POPUP, owner);
  ShowWindow(w, SW_SHOWNOACTIVATE);
  int shown = IsWindowVisible(w);
  DestroyWindow(w);
  return shown;
}
static HWND known(int kind, uint64_t profile, HWND w) {
  uint64_t token = shim_lifecycle_window_reserve(kind);
  shim_lifecycle_window_profile(token, profile);
  shim_lifecycle_window_bind(token, (uintptr_t)w);
  return w;
}

int main(void) {
  HWND shell = known(SHIM_WINDOW_SHELL, 0, window_at(WS_POPUP | WS_VISIBLE, NULL));
  HWND secure = known(SHIM_WINDOW_PAGE, 7, window_at(WS_CHILD | WS_VISIBLE, shell));
  HWND page = known(SHIM_WINDOW_PAGE, 0, window_at(WS_CHILD, shell));
  HWND popup = known(SHIM_WINDOW_POPUP, 0, window_at(WS_POPUP | WS_VISIBLE, NULL));
  shim_lifecycle_browser_t entry = {.profile = 7, .created = 1};
  shim_lifecycle_browsers = &entry;
  if (!shim_secure_transients_start()) return 2;

  EXPECT(made_for(secure) == 7, "a Secure page's dialog is guarded");
  EXPECT(made_for(popup) == 0, "an ordinary popup's dialog is left alone beside a visible Secure page");
  EXPECT(made_for(shell) == 7, "a dialog owned by the shell showing a Secure page is guarded");
  SetFocus(secure);
  EXPECT(made_for(NULL) == 7, "an ownerless menu of the focused Secure page is guarded");
  HWND menu = window_at(WS_POPUP, secure);
  SetFocus(popup);
  EXPECT(made_for(menu) == 7, "a Secure menu's submenu is guarded");
  DestroyWindow(menu);
  EXPECT(made_for(NULL) == 0, "an ownerless menu of the focused ordinary popup is left alone");
  capture_works = 0;
  EXPECT(shows(popup) && shows(NULL), "ordinary windows show when Windows refuses the exclusion");
  EXPECT(!shows(secure), "a Secure page's dialog does not show when Windows refuses the exclusion");
  capture_works = 1;
  EXPECT(shows(secure), "a protected Secure dialog shows");

  shim_lifecycle_browser_t opening = {.next = &entry, .profile = 7};
  shim_lifecycle_browsers = &opening;
  EXPECT(made_for(NULL) == 7, "a window made while a Secure popup is being created is guarded");
  EXPECT(made_for(popup) == 0, "an owned ordinary dialog is left alone even then");
  shim_lifecycle_browsers = &entry;

  /* The operator switches to an ordinary tab. */
  ShowWindow(secure, SW_HIDE);
  ShowWindow(page, SW_SHOWNA);
  SetFocus(page);
  EXPECT(made_for(NULL) == 0, "an ordinary tab's ownerless menu is left alone beside a hidden Secure tab");
  EXPECT(made_for(shell) == 0, "a dialog of the shell showing an ordinary page is left alone");

  ShowWindow(secure, SW_SHOWNA);
  unsigned int unconfirmed = 0;
  shim_profile_hide(7, &unconfirmed);
  SetFocus(popup);
  EXPECT(shows(popup) && shows(NULL), "ordinary windows show after sign-out");
  EXPECT(!shows(secure), "a signed-out Secure page shows no dialog");
  shim_secure_transients_stop();
  if (!failed) printf("ok\n");
  return failed;
}
