//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_site_policy.h"

typedef struct {
  cef_request_context_handler_t api;
  LONG refs;
  int kind;
  void* profile;
} context_readiness_handler_t;

static void CEF_CALLBACK context_add(cef_base_ref_counted_t* b) {
 InterlockedIncrement(&((context_readiness_handler_t*)b)->refs);
}
static int CEF_CALLBACK context_one(cef_base_ref_counted_t* b) {
 return shim_life_atomic_load(&((context_readiness_handler_t*)b)->refs)==1;
}
static int CEF_CALLBACK context_any(cef_base_ref_counted_t* b) {
 return shim_life_atomic_load(&((context_readiness_handler_t*)b)->refs)>0;
}
static int CEF_CALLBACK context_release(cef_base_ref_counted_t* b) {
 context_readiness_handler_t* h=(context_readiness_handler_t*)b;
 if(InterlockedDecrement(&h->refs))return 0;
 if(h->profile)shim_profile_handler_destroyed(h->profile);
 free(h);return 1;
}

/* Bits 0-2: content, shell, secure initialized; bits 3-5: the same contexts'
 * callbacks reported a nil context (context_readiness.go reads both masks). */
static unsigned int g_context_readiness;

static unsigned int ready_bit(int kind) {
  if (kind == SHIM_CONTEXT_CONTENT) return 1u;
  if (kind == SHIM_CONTEXT_SHELL) return 2u;
  return kind == SHIM_CONTEXT_SECURE ? 4u : 0u;
}

static void CEF_CALLBACK request_context_initialized(
    cef_request_context_handler_t* self,
    cef_request_context_t* request_context) {
  context_readiness_handler_t* handler =
      (context_readiness_handler_t*)self;
  unsigned int bit = ready_bit(handler->kind);
  if(handler->profile)shim_profile_handler_ready(handler->profile,request_context!=NULL);
  if (bit == 0) goto done;
  if (request_context != NULL && handler->kind == SHIM_CONTEXT_CONTENT)
    shim_profile_prefs_apply(request_context);
  if (request_context != NULL && handler->kind == SHIM_CONTEXT_SECURE)
    shim_secure_prefs_apply(request_context);
  __atomic_fetch_or(&g_context_readiness,
                    request_context != NULL ? bit : bit << 3,
                    __ATOMIC_RELEASE);
done:
  /* CEF hands this callback its own context reference (request_context_
   * handler cpptoc); the shim keeps its own elsewhere (gormlin_bugs:591). */
  if (request_context != NULL)
    request_context->base.base.release(&request_context->base.base);
}

/* A service or shared worker of the content profile has no browser; the site
 * check attributes its requests by origin (shim_site_resource.c). */
static cef_resource_request_handler_t* CEF_CALLBACK content_worker_request(
    cef_request_context_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, int is_navigation,
    int is_download, const cef_string_t* request_initiator,
    int* disable_default_handling) {
  (void)self; (void)is_navigation; (void)is_download; (void)disable_default_handling;
  return shim_site_worker_request(browser, frame, request, request_initiator, 0, 0);
}

void shim_context_readiness_reset(void) {
  __atomic_store_n(&g_context_readiness, 0u, __ATOMIC_RELEASE);
}

/* Forgets one context's ready and failed bits before it is replaced. */
void shim_context_readiness_clear(int kind) {
  unsigned int bit = ready_bit(kind);
  __atomic_fetch_and(&g_context_readiness, ~(bit | bit << 3), __ATOMIC_RELEASE);
}

unsigned int shim_context_readiness_state(void) {
  return __atomic_load_n(&g_context_readiness, __ATOMIC_ACQUIRE);
}

int shim_content_profile_is_dark(void) {
  return shim_profile_is_dark(shim_context_for_kind(SHIM_CONTEXT_CONTENT));
}

cef_request_context_t* shim_context_create_ready(
    const cef_request_context_settings_t* settings, int kind) {
 return shim_context_create_profile(settings,kind,0);
}
cef_request_context_t* shim_context_create_profile(
    const cef_request_context_settings_t* settings,int kind,uint64_t generation) {
  if (settings == NULL || ready_bit(kind) == 0 ||
      p_cef_request_context_create_context == NULL) return NULL;
  context_readiness_handler_t* handler =
      (context_readiness_handler_t*)calloc(1,sizeof(*handler));
  if (handler == NULL) return NULL;
  handler->api.base.size=sizeof(handler->api);
  handler->api.base.add_ref=context_add;
  handler->api.base.release=context_release;
  handler->api.base.has_one_ref=context_one;
  handler->api.base.has_at_least_one_ref=context_any;
  handler->refs=1;
  handler->kind = kind;
  handler->profile=shim_profile_handler_owner(generation);
  handler->api.on_request_context_initialized = request_context_initialized;
  if (kind == SHIM_CONTEXT_CONTENT)
    handler->api.get_resource_request_handler = content_worker_request;
  handler->api.base.add_ref(&handler->api.base);
  cef_request_context_t* context =
      p_cef_request_context_create_context(settings, &handler->api);
  handler->api.base.release(&handler->api.base);
  return context;
}
