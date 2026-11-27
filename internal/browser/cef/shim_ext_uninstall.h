#ifndef CEF_SHIM_EXT_UNINSTALL_H
#define CEF_SHIM_EXT_UNINSTALL_H

#include <stddef.h>

enum {
  SHIM_EXT_UNINSTALL_ANCHOR_FAILED = 1,
  SHIM_EXT_UNINSTALL_OWNER_NOT_VISIBLE = 2,
};

typedef struct {
  void* registration;
  int anchor_failure;
  unsigned long long child;
  int x, y;
  int browser_id;
  int dark;
  int restore_failed;
} shim_ext_uninstall_t;

const char* shim_ext_uninstall_begin(int handle, unsigned long long owner,
    int message_id, const void* request, size_t request_size, shim_ext_uninstall_t* state);
void shim_ext_uninstall_end(int handle, shim_ext_uninstall_t* state);

#endif
