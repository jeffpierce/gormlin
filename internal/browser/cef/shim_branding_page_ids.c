//go:build windows || darwin || linux

/* Page browser IDs that carry page branding, for CEF's IO thread. The slot
 * table is owned and freed on the UI thread (shim_slot_state.h), so request
 * header and worker response filter callbacks must not walk it. The UI thread
 * adds an ID when a page browser is adopted (shim_branding_create) and removes
 * it when the slot retires (shim_branding_retire); IO-thread readers only
 * load. Browser IDs are never reused, so a stale read can only brand a
 * request of a page that is closing. */
#include "shim_internal.h"
#include "shim_branding.h"

#define BRANDING_PAGE_IDS 512

static int g_page_ids[BRANDING_PAGE_IDS];

int shim_branding_page_id_add(int browser_id) {
  int free_slot = -1;
  if (browser_id <= 0) return 0;
  for (int i = 0; i < BRANDING_PAGE_IDS; i++) {
    int id = __atomic_load_n(&g_page_ids[i], __ATOMIC_ACQUIRE);
    if (id == browser_id) return 1;
    if (id == 0 && free_slot < 0) free_slot = i;
  }
  if (free_slot < 0) return 0;
  __atomic_store_n(&g_page_ids[free_slot], browser_id, __ATOMIC_RELEASE);
  return 1;
}

void shim_branding_page_id_remove(int browser_id) {
  if (browser_id <= 0) return;
  for (int i = 0; i < BRANDING_PAGE_IDS; i++)
    if (__atomic_load_n(&g_page_ids[i], __ATOMIC_ACQUIRE) == browser_id)
      __atomic_store_n(&g_page_ids[i], 0, __ATOMIC_RELEASE);
}

int shim_branding_page_id_registered(int browser_id) {
  if (browser_id <= 0) return 0;
  for (int i = 0; i < BRANDING_PAGE_IDS; i++)
    if (__atomic_load_n(&g_page_ids[i], __ATOMIC_ACQUIRE) == browser_id)
      return 1;
  return 0;
}
