#ifndef CEF_SHIM_DOWNLOAD_POLICY_H
#define CEF_SHIM_DOWNLOAD_POLICY_H

#include "shim_context_kind.h"

enum {
  SHIM_DOWNLOAD_ALLOWED = 0,
  SHIM_DOWNLOAD_PRIVATE = 1,
  SHIM_DOWNLOAD_SECURE = 2,
  SHIM_DOWNLOAD_CONTEXT_UNKNOWN = 3,
  SHIM_DOWNLOAD_CONTEXT_UNTRACKED = 4
};

enum {
  SHIM_DOWNLOAD_CAN = 1,
  SHIM_DOWNLOAD_BEFORE = 2,
  SHIM_DOWNLOAD_UPDATE = 3,
  SHIM_DOWNLOAD_MENU = 4,
  SHIM_DOWNLOAD_ATTACHMENT = 5,
  SHIM_DOWNLOAD_SAVE_PAGE = 6
};

/* Save is permitted only for a positively classified persistent profile.
 * Private / Secure evidence always wins, including while a popup or default
 * Chrome client has no adopted Gormlin tab. */
static inline int shim_download_policy(int slot_kind, int lifecycle_kind,
                                        int actual_kind) {
  if (slot_kind == SHIM_CONTEXT_PRIVATE || lifecycle_kind == SHIM_CONTEXT_PRIVATE ||
      actual_kind == SHIM_CONTEXT_PRIVATE)
    return SHIM_DOWNLOAD_PRIVATE;
  if (slot_kind == SHIM_CONTEXT_SECURE || lifecycle_kind == SHIM_CONTEXT_SECURE ||
      actual_kind == SHIM_CONTEXT_SECURE)
    return SHIM_DOWNLOAD_SECURE;
  if (actual_kind == SHIM_CONTEXT_CONTENT || actual_kind == SHIM_CONTEXT_SHELL)
    return SHIM_DOWNLOAD_ALLOWED;
  return SHIM_DOWNLOAD_CONTEXT_UNKNOWN;
}

#endif
