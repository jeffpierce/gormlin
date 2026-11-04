//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_request_context_handler_capi.h"

typedef struct {
  cef_request_context_handler_t api;
  int kind;
} context_readiness_handler_t;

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
  if (bit == 0) return;
  if (request_context != NULL && handler->kind == SHIM_CONTEXT_CONTENT)
    shim_profile_prefs_apply(request_context);
  if (request_context != NULL && handler->kind == SHIM_CONTEXT_SECURE)
    shim_secure_prefs_apply(request_context);
  __atomic_fetch_or(&g_context_readiness,
                    request_context != NULL ? bit : bit << 3,
                    __ATOMIC_RELEASE);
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

cef_request_context_t* shim_context_create_ready(
    const cef_request_context_settings_t* settings, int kind) {
  if (settings == NULL || ready_bit(kind) == 0 ||
      p_cef_request_context_create_context == NULL) return NULL;
  context_readiness_handler_t* handler =
      (context_readiness_handler_t*)shim_nav_rc_new(
          sizeof(cef_request_context_handler_t), sizeof(*handler));
  if (handler == NULL) return NULL;
  handler->kind = kind;
  handler->api.on_request_context_initialized = request_context_initialized;
  handler->api.base.add_ref(&handler->api.base);
  cef_request_context_t* context =
      p_cef_request_context_create_context(settings, &handler->api);
  handler->api.base.release(&handler->api.base);
  return context;
}
