//go:build windows || darwin || linux
#include "shim_internal.h"
#include "shim_home.h"
#include "shim_secure_capture.h"

typedef struct profile_record {
 struct profile_record* next;
 uint64_t epoch,generation,attempt;
 cef_request_context_t* context;
 unsigned int leases;
 int retiring,transferred,declined;
 int forced; /* a sign-out's retirement: no page may keep this profile */
 LONG ready,destroyed;
} profile_record_t;
static profile_record_t *profiles,*current;
static uint64_t next_generation;
unsigned int shim_profile_application_leases(void){
 unsigned int count=0;
 for(profile_record_t* p=profiles;p;p=p->next)if(p->epoch==shim_lifecycle_epoch)count+=p->leases;
 return count;
}
extern void goCefProfileChanged(unsigned long long,unsigned long long,int);

static profile_record_t* find(uint64_t epoch,uint64_t generation) {
 for(profile_record_t* p=profiles;p;p=p->next)
  if(p->epoch==epoch && p->generation==generation)return p;
 return NULL;
}
static void publish(profile_record_t* p,int state) {
 goCefProfileChanged(p->epoch,p->generation,state);
}
void* shim_profile_handler_owner(uint64_t generation) {
 return find(shim_lifecycle_epoch,generation);
}
void shim_profile_handler_ready(void* owner,int success) {
 profile_record_t* p=owner;if(!p)return;
 shim_life_atomic_store(&p->ready,success?1:-1);publish(p,success?1:-1);
}
void shim_profile_handler_destroyed(void* owner) {
 profile_record_t* p=owner;if(!p)return;
 shim_life_atomic_store(&p->destroyed,1);publish(p,3);
}
uint64_t shim_lifecycle_secure_generation(void) {
 return current?current->generation:0;
}
uint64_t shim_profile_for_browser(uint64_t key) {
 shim_lifecycle_browser_t* e=shim_lifecycle_find(key);
 return e && !e->retired && e->kind==SHIM_CONTEXT_SECURE?e->profile:0;
}
int shim_page_profile_show_allowed(int handle) {
 uint64_t generation=shim_profile_for_browser(shim_lifecycle_browser_key(handle));
 if(shim_profile_show_allowed(generation))return 1;
 shim_slot_t* slot=shim_slot_get(handle);
 shim_secure_surface_receipt("page_window","secure_signed_out","show_refused",generation,slot?slot->browser_id:0,0);
 return 0;
}
cef_request_context_t* shim_secure_context(void) {
 return current?current->context:NULL;
}
int shim_profile_admits_creation(uint64_t generation) {
 if(!generation)return 1;
 profile_record_t* p=find(shim_lifecycle_epoch,generation);
 return p && p==current && p->context && !p->retiring && shim_profile_show_allowed(generation) &&
  shim_home_secure_registered(p->context) && !shim_life_atomic_load(&p->destroyed);
}
int shim_profile_start(void) {
 if(current && !shim_life_atomic_load(&current->destroyed))return current->context!=NULL;
 if(!shim_lifecycle_admits_creation())return 0;
#if defined(_WIN32) || defined(__linux__)
 if(!shim_devtools_quarantine_ready())return shim_creation_fail("secure_devtools_quarantine_unavailable");
#endif
#if defined(_WIN32)
 if(!shim_secure_transients_start())return shim_creation_fail("secure_transient_guard_unavailable");
#endif
 profile_record_t* p=calloc(1,sizeof(*p));if(!p)return 0;
 p->epoch=shim_lifecycle_epoch;p->generation=++next_generation;
 p->next=profiles;profiles=p;current=p;
 cef_request_context_settings_t settings;memset(&settings,0,sizeof(settings));
 settings.size=sizeof(settings);
 p->context=shim_context_create_profile(&settings,SHIM_CONTEXT_SECURE,p->generation);
 if(!p->context){shim_life_atomic_store(&p->destroyed,1);publish(p,-1);return 0;}
 return 1;
}
void shim_secure_context_stop(void) {
 if(!current || !current->context || current->transferred)return;
 profile_record_t* p=current;
 cef_request_context_t* context=p->context;if(!p->leases)p->context=NULL;
 p->retiring=1;p->transferred=1;publish(p,2);
 context->base.base.release(&context->base.base);
}
uint64_t shim_profile_acquire(uint64_t epoch,uint64_t generation,int prepare) {
 if(epoch!=shim_lifecycle_epoch)return 0;
 if(prepare){
  if(!shim_lifecycle_admits_creation())return 0;
  if(!current || shim_life_atomic_load(&current->destroyed)){
   if(!shim_secure_context_start())return 0;
  }
  /* Registration is its own retained setup stage. A context callback alone
   * cannot turn a previous registration failure into a ready profile. */
  if(!shim_home_secure_register())return 0;
  generation=current->generation;
 }
 profile_record_t* p=find(epoch,generation);
 if(!p || !p->context || p->transferred || shim_life_atomic_load(&p->destroyed))return 0;
 if(prepare && p->retiring)return 0;
 p->context->base.base.add_ref(&p->context->base.base);
 p->leases++;return p->generation;
}
void shim_profile_release(uint64_t epoch,uint64_t generation) {
 profile_record_t* p=find(epoch,generation);
 if(p && p->leases){
  cef_request_context_t* context=p->context;p->leases--;
  if(!p->leases && p->transferred)p->context=NULL;
  if(context)context->base.base.release(&context->base.base);publish(p,0);
 }
}
cef_request_context_t* shim_profile_context_acquire(uint64_t epoch,uint64_t generation) {
 profile_record_t* p=find(epoch,generation);
 if(!p || !p->context || !p->leases || shim_life_atomic_load(&p->destroyed))return NULL;
 p->context->base.base.add_ref(&p->context->base.base);return p->context;
}
// UI-only borrowed root, never valid after transfer or across a native call.
cef_request_context_t* shim_profile_context_borrow(uint64_t epoch,uint64_t generation) {
 profile_record_t* p=find(epoch,generation);
 if(epoch!=shim_lifecycle_epoch || !p || p->transferred ||
    shim_life_atomic_load(&p->destroyed) || shim_life_atomic_load(&p->ready)!=1)return NULL;
 return p->context;
}
int shim_profile_generation_ready(uint64_t epoch,uint64_t generation) {
 profile_record_t* p=find(epoch,generation);return p?shim_life_atomic_load(&p->ready):-1;
}
int shim_profile_cookie_allowed(uint64_t epoch,uint64_t generation,int importing) {
 profile_record_t* p=find(epoch,generation);
 if(!p || !p->context || !p->leases || shim_life_atomic_load(&p->ready)!=1 ||
    shim_life_atomic_load(&p->destroyed))return 0;
 return !importing || (shim_lifecycle_admits_creation() && !p->retiring && !p->transferred);
}
int shim_create_secure_profile(uint64_t epoch,uint64_t generation,void* parent,
 int x,int y,int width,int height,const unsigned short* url,int length) {
 profile_record_t* p=find(epoch,generation);
 if(!p || p!=current || !p->leases || !shim_profile_admits_creation(generation) ||
    shim_life_atomic_load(&p->ready)!=1 || !shim_lifecycle_admits_creation())
  return shim_creation_fail("secure_profile_not_eligible");
 return shim_create_secure_browser(parent,x,y,width,height,url,length);
}
int shim_profile_state(uint64_t epoch,uint64_t generation) {
 profile_record_t* p=find(epoch,generation);if(!p)return -1;
 if(shim_life_atomic_load(&p->destroyed))return 3;
 if(p->declined)return 4;
 return p->transferred?2:0;
}
/* A browser whose profile a forced retirement owns: its own lifecycle entry's
 * profile, or (a popup or DevTools without one) its request context. */
int shim_profile_forces_leave(cef_browser_t* browser) {
 if(!browser)return 0;
 shim_lifecycle_browser_t* e=shim_lifecycle_find_browser(browser);
 if(e && e->profile){profile_record_t* p=find(shim_lifecycle_epoch,e->profile);return !shim_profile_show_allowed(e->profile) || (p && p->forced);}
 int forced=0;
 cef_browser_host_t* host=browser->get_host(browser);if(!host)return 0;
 cef_request_context_t* context=host->get_request_context?host->get_request_context(host):NULL;
 if(context){
  for(profile_record_t* p=profiles;p && !forced;p=p->next)
   if(p->epoch==shim_lifecycle_epoch && p->forced && p->context){
    p->context->base.base.add_ref(&p->context->base.base); /* is_same takes the argument's reference */
    forced=context->is_same(context,p->context);
   }
  context->base.base.release(&context->base.base);
 }
 host->base.release(&host->base);
 return forced;
}
int shim_profile_retire(uint64_t epoch,uint64_t generation,uint64_t attempt,int forced) {
 shim_lifecycle_collect();shim_lifecycle_poll_windows();
 profile_record_t* p=find(epoch,generation);if(!p || !attempt)return -1;
 if(shim_life_atomic_load(&p->destroyed))return 3;
 if(p->transferred)return 2;
 if(p->attempt && p->attempt!=attempt && !p->declined && !forced)return -1;
 p->attempt=attempt;p->retiring=1;p->declined=0;
 if(forced && !p->forced){
  p->forced=1;
  /* Prompts already waiting are answered Leave; later ones never show. */
  extern void shim_jsdialog_leave_profile(uint64_t);shim_jsdialog_leave_profile(generation);
 }
 forced=p->forced;
 int pending=0;
 for(shim_lifecycle_browser_t* e=shim_lifecycle_browsers;e;e=e->next){
  if(e->profile!=generation || e->retired)continue;
  if(!forced && e->declined && (e->close_attempt==attempt || e->join_attempt==attempt)){p->declined=1;p->retiring=0;return 4;}
  pending=1;
  if(e->created){
   int rc=shim_lifecycle_close(e->token,attempt,forced?SHIM_LIFECYCLE_CLOSE_SIGN_OUT:0);
   if(forced && rc<=0 && rc!=e->signout_close_error){
    shim_secure_surface_receipt(e->secure_devtools?"devtools_window":(e->handle>0?"page_window":"popup_window"),
                                "secure_signed_out","close_failed",generation,e->browser_id,rc);
    e->signout_close_error=rc;
   }
  }
 }
 if(pending || shim_lifecycle_profile_windows(generation))return 0;
 extern void shim_page_permission_profile_retiring(uint64_t,uint64_t);
 shim_page_permission_profile_retiring(epoch,generation);
 if(!shim_home_secure_unregister_exact(p->context))return -2;
 cef_request_context_t* context=p->context;if(!p->leases)p->context=NULL;p->transferred=1;
 publish(p,2);if(context)context->base.base.release(&context->base.base);
 return shim_life_atomic_load(&p->destroyed)?3:2;
}
