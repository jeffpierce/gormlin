//go:build windows || darwin || linux
#include "shim_internal.h"

extern int goCefPagePermissionPolicy(unsigned long long, unsigned long long,
    unsigned long long, int, int, unsigned long long, int, unsigned int,
    const unsigned short*, int, unsigned long long*, unsigned long long*, int*);

void shim_pp_policy_read(const pp_target_t* t, unsigned long long request,
                         pp_policy_t* p) {
  memset(p, 0, sizeof(*p));
  /* F's exact native generation/creation fence, not a Go-tab inference. Stay
   * reopens it; actual retirement clears the G owner separately. */
  if(t->kind==SHIM_CONTEXT_SECURE && !shim_profile_admits_creation(t->profile))return;
  p->valid = goCefPagePermissionPolicy(t->epoch, t->browser_key, t->profile,
      t->kind, t->handle, request, t->media, t->requested, t->origin,
      t->origin_len, &p->revision, &p->session_revision, p->states);
}

int shim_pp_policy_mode(const pp_target_t* t, unsigned long long request,
    int bit, cef_content_setting_types_t type) {
  pp_policy_t p;
  shim_pp_policy_read(t, request, &p);
  if (!p.valid || p.states[bit] >= 2) return PP_MODE_BLOCK;
  if (p.states[bit] == 1) return PP_MODE_ALLOW;
  return shim_pp_once_holds(t, type) ? PP_MODE_ALLOW : PP_MODE_DEFAULT;
}
