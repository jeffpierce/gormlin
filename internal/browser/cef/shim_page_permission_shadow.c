//go:build windows || darwin || linux
#include "shim_internal.h"
#include "shim_page_permission_store.h"

/* UI-only effect coordinates, not rules. Keep every observed embedding pair
 * until its context retires, so a later origin-wide choice can reconcile all
 * prior writes. No decisions/revisions are cached and nothing is persisted.
 * Each node owns its exact context through the same target lifetime accounting.
 * Allocation refusal happens BEFORE cont(), never after an untracked grant. */
typedef struct shadow_coordinate {
  struct shadow_coordinate* next;
  pp_target_t target;
} shadow_coordinate_t;
static shadow_coordinate_t* coordinates;

int shim_pp_shadow_capture(const pp_target_t* t) {
  if (!t->context) return 0;
  int mapped = 0;
  for (int bit=0; bit<32; bit++)
    if ((t->requested & (1u<<bit)) && shim_pp_kind(t->media,bit,NULL,NULL)) mapped=1;
  if (!mapped) return 1;
  for (shadow_coordinate_t* n=coordinates;n;n=n->next) {
    pp_target_t* held=&n->target;
    if (held->media==t->media && shim_pp_context_equal(held->context,t->context) &&
        shim_pp_origin_equal(held->origin,held->origin_len,t->origin,t->origin_len) &&
        shim_pp_origin_equal(held->top,held->top_len,t->top,t->top_len)) {
      held->requested |= t->requested; return 1;
    }
  }
  shadow_coordinate_t* n=calloc(1,sizeof(*n));
  if (!n) return 0;
  shim_pp_target_retain(&n->target,t);
  /* A retired source browser does not invalidate this profile-owned effect. */
  n->target.browser_key=0;
  n->next=coordinates;coordinates=n;return 1;
}

static int reconcile(uint64_t epoch,unsigned long long request) {
  size_t count=0,i=0;
  int settled=1;
  for(shadow_coordinate_t* n=coordinates;n;n=n->next)
    if(n->target.epoch==epoch)count++;
  if(!count)return 1;
  pp_target_t* held=calloc(count,sizeof(*held));
  if(!held)return 0;
  for(shadow_coordinate_t* n=coordinates;n;n=n->next)
    if(n->target.epoch==epoch)shim_pp_target_retain(&held[i++],&n->target);
  /* Native writes can reenter retirement and free the list. Independent refs
   * keep this finite snapshot alive; each write re-reads the current owner. */
  for(i=0;i<count;i++) {
    pp_policy_t p;shim_pp_policy_read(&held[i],request,&p);
    if(p.valid)for(int bit=0;bit<32;bit++) {
      cef_content_setting_types_t type;
      if((held[i].requested&(1u<<bit)) && (p.states[bit]==1 || p.states[bit]==2) &&
          shim_pp_kind(held[i].media,bit,&type,NULL))
        shim_pp_once_forget(held[i].context,held[i].origin,held[i].origin_len,type);
    }
    if(!shim_pp_settle(&held[i],request,11,PP_MODE_DEFAULT))settled=0;
    shim_pp_target_release(&held[i]);
  }
  free(held);return settled;
}

int shim_pp_shadow_reconcile(uint64_t epoch) {return reconcile(epoch,0);}

int shim_page_permission_reconcile_claim(unsigned long long epoch,unsigned long long request) {
  return reconcile(epoch,request);
}

int shim_page_permission_reconcile(unsigned long long epoch) {
  return shim_pp_shadow_reconcile(epoch);
}

void shim_pp_shadow_end(uint64_t epoch,uint64_t profile,int all) {
  shadow_coordinate_t* detached=NULL;
  shadow_coordinate_t** link=&coordinates;
  while(*link) {
    shadow_coordinate_t* n=*link;
    if(n->target.epoch!=epoch || (!all && n->target.profile!=profile)) {
      link=&n->next;continue;
    }
    *link=n->next;n->next=detached;detached=n;
  }
  /* Detach before releasing: a final context release can reenter retirement. */
  while(detached) {shadow_coordinate_t* n=detached;detached=n->next;
    shim_pp_target_release(&n->target);free(n);}
}
