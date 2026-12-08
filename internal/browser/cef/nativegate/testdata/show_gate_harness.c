/* Runs shim_lifecycle_window.c's native show gate without CEF. The test
 * prepends the real source (its shim_internal.h include removed) to this file. */
#include <stdio.h>

int shim_lifecycle_phase = SHIM_LIFE_RUNNING;
void shim_lifecycle_changed(void) {}
void goCefSecureSurfaceReceipt(char* s, char* c, char* e, uint64_t g, int id, int err) {
  (void)s; (void)c; (void)e; (void)g; (void)id; (void)err;
}

static uintptr_t hid[8];
static int hid_n;
static int hide_confirms = 1;
#if defined(_WIN32)
void shim_secure_transients_hide(uint64_t generation, unsigned int* confirmed, unsigned int* unconfirmed) {
  (void)generation;
  (void)confirmed;
  (void)unconfirmed;
}
#endif

int shim_window_native_hide(uintptr_t h) {
  if (hid_n < 8) hid[hid_n++] = h;
  return hide_confirms;
}
static int hid_handle(uintptr_t h) {
  for (int i = 0; i < hid_n; i++) if (hid[i] == h) return 1;
  return 0;
}

static int failed;
#define EXPECT(cond, what) do { if (!(cond)) { printf("FAIL %s\n", what); failed = 1; } } while (0)

int main(void) {
  uint64_t popup = shim_lifecycle_window_reserve(SHIM_WINDOW_POPUP);
  uint64_t devtools = shim_lifecycle_window_reserve(SHIM_WINDOW_POPUP);
  uint64_t other = shim_lifecycle_window_reserve(SHIM_WINDOW_POPUP);
  shim_lifecycle_window_profile(popup, 7);
  shim_lifecycle_window_profile(other, 8);

  EXPECT(shim_profile_show_allowed(7), "profile 7 may show before its sign-out");
  EXPECT(shim_lifecycle_window_show_allowed(popup), "popup may show before its sign-out");

  shim_profile_fence(7);
  EXPECT(hid_n == 0 && !shim_profile_show_allowed(7), "the fence takes effect before any native hide");

  unsigned int unconfirmed = 0;
  unsigned int hidden = shim_profile_hide(7, &unconfirmed);
  EXPECT(hidden == 0 && unconfirmed == 1, "an unbound popup is counted unconfirmed, not hidden");

  /* First show, before the bind: the gate refuses it. */
  EXPECT(!shim_profile_show_allowed(7), "a hidden profile may not show");
  EXPECT(!shim_lifecycle_window_show_allowed(popup), "a hidden profile's popup may not show before its bind");
  /* The bind that comes later hides it natively. */
  shim_lifecycle_window_bind(popup, 0x100);
  EXPECT(hid_handle(0x100), "a hidden profile's popup is hidden at its bind");
  EXPECT(!shim_lifecycle_window_show_allowed(popup), "a hidden profile's popup may not show after its bind");

  /* A window given the hidden profile after the hide (DevTools) is hidden too. */
  shim_lifecycle_window_bind(devtools, 0x200);
  shim_lifecycle_window_profile(devtools, 7);
  EXPECT(hid_handle(0x200), "a window given a hidden profile later is hidden");
  EXPECT(!shim_lifecycle_window_show_allowed(devtools), "a window given a hidden profile later may not show");

  /* Other profiles and no profile are untouched. */
  EXPECT(shim_profile_show_allowed(8) && shim_lifecycle_window_show_allowed(other), "another profile still shows");
  EXPECT(shim_profile_show_allowed(0), "generation 0 (no secure profile) always shows");
  EXPECT(!hid_handle(0x300), "nothing else was hidden");

  /* A second hide, now bound, confirms through the platform. */
  hidden = shim_profile_hide(7, &unconfirmed);
  EXPECT(hidden == 2 && unconfirmed == 0, "bound windows are confirmed hidden");
  hide_confirms = 0;
  hidden = shim_profile_hide(7, &unconfirmed);
  EXPECT(hidden == 0 && unconfirmed == 2, "a platform hide that is not confirmed stays unconfirmed");

  if (!failed) printf("ok\n");
  return failed;
}
