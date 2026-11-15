//go:build windows || darwin || linux
#include "shim_internal.h"
#include "shim_page_permission_store.h"

/* A bounded retained EFFECT owner, never a callback replay or rule registry.
 * Reserve before consumption. Go keeps the matching intent/recovery owner.
 * These exact context refs survive the answer stack until explicit release
 * or the existing exact profile/shutdown drain. UI thread only. */
#define PP_EFFECT_MAX 64
typedef struct {unsigned long long id;pp_target_t target;} effect_t;
static effect_t effects[PP_EFFECT_MAX];
extern void goCefPagePermissionEffectRetired(unsigned long long,unsigned long long,int);

static effect_t* find(uint64_t epoch,unsigned long long id,uint64_t browser,uint64_t profile) {
  for(int i=0;i<PP_EFFECT_MAX;i++)if(effects[i].id==id &&
      effects[i].target.epoch==epoch && effects[i].target.browser_key==browser &&
      effects[i].target.profile==profile)return &effects[i];
  return NULL;
}

int shim_pp_effect_reserve(const pp_target_t* t,unsigned long long id) {
  if(find(t->epoch,id,t->browser_key,t->profile))return 1;
  for(int i=0;i<PP_EFFECT_MAX;i++)if(!effects[i].id) {
    effects[i].id=id;shim_pp_target_retain(&effects[i].target,t);return 1;
  }
  return 0;
}

int shim_pp_effect_release(uint64_t epoch,unsigned long long id,uint64_t browser,uint64_t profile) {
  effect_t* e=find(epoch,id,browser,profile);if(!e)return 0;
  effect_t done=*e;memset(e,0,sizeof(*e));
  shim_pp_target_release(&done.target);return 1;
}

int shim_page_permission_effect_release(unsigned long long epoch,unsigned long long id,
    unsigned long long browser,unsigned long long profile) {
  return shim_pp_effect_release(epoch,id,browser,profile);
}

void shim_pp_effect_end(uint64_t epoch,uint64_t profile,int all) {
  for(int i=0;i<PP_EFFECT_MAX;i++)if(effects[i].id && effects[i].target.epoch==epoch &&
      (all || effects[i].target.profile==profile)) {
    effect_t done=effects[i];memset(&effects[i],0,sizeof(effects[i]));
    shim_pp_target_release(&done.target);
    goCefPagePermissionEffectRetired(epoch,done.id,all?5:4);
  }
}

int shim_page_permission_effect_reconcile(unsigned long long epoch,unsigned long long id,
    unsigned long long browser,unsigned long long profile,unsigned long long revision,
    unsigned long long session_revision) {
  effect_t* e=find(epoch,id,browser,profile);if(!e)return 0;
  pp_target_t held;shim_pp_target_retain(&held,&e->target);
  pp_policy_t p;shim_pp_policy_read(&held,id,&p);
  int result=-3;
  if(p.valid && p.revision==revision && p.session_revision==session_revision) {
    result=shim_pp_settle(&held,id,11,PP_MODE_DEFAULT) &&
        shim_page_permission_reconcile_claim(epoch,id)?1:-5;
    pp_policy_t after;shim_pp_policy_read(&held,id,&after);
    if(!after.valid || p.revision!=after.revision || p.session_revision!=after.session_revision)result=-3;
  }
  shim_pp_target_release(&held);return result;
}
