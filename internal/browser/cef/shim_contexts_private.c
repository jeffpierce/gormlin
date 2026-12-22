//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_home.h"
#include "shim_site_policy.h"

/* UI-thread owned. CEF keeps its own context references for dying browsers;
 * once the final tab retires, no future tab can get this session's context. */
static cef_request_context_t* private_context;
static ULONGLONG private_started;
static unsigned int private_peak_tabs;

extern void goCefPrivateSession(int, unsigned int, unsigned long long);

cef_request_context_t* shim_private_context(void) { return private_context; }

static int private_context_is_isolated(cef_request_context_t* actual) {
  if (!actual || !actual->get_cache_path || shim_context_shares_other(actual, 0)) return 0;
  cef_string_userfree_t path = actual->get_cache_path(actual);
  int in_memory = !path || !path->length;
  if (path) p_cef_string_userfree_utf16_free(path);
  return in_memory;
}

int shim_extension_source_context_kind(cef_browser_t* browser) {
  cef_browser_host_t* host = browser->get_host(browser);
  cef_request_context_t* actual = host ? host->get_request_context(host) : NULL;
  if (host) host->base.release(&host->base);
  if (!actual) return 0;
  int kind = 0;
  const int kinds[] = {SHIM_CONTEXT_CONTENT, SHIM_CONTEXT_SECURE};
  for (size_t i = 0; i < sizeof(kinds) / sizeof(kinds[0]); i++) {
    cef_request_context_t* expected = shim_context_for_kind(kinds[i]);
    if (!expected) continue;
    expected->base.base.add_ref(&expected->base.base);
    if (actual->is_same(actual, expected)) {
      kind = kinds[i];
      break;
    }
  }
  /* The default client marks Chrome-UI creation. An unowned context with
   * an empty cache path is CEF's incognito mode, never one of our profiles. */
  if (!kind && private_context_is_isolated(actual)) kind = SHIM_CONTEXT_PRIVATE;
  actual->base.base.release(&actual->base.base);
  return kind;
}

int shim_private_context_prepare(void) {
  if (private_context) return 1;
  if (!shim_lifecycle_admits_creation() || !p_cef_request_context_create_context) return 0;
  cef_request_context_settings_t settings = {0};
  settings.size = sizeof(settings); /* No cache path and no Secure cookie jar. */
  cef_request_context_handler_t* sites = shim_site_context_handler(1);
  if (!sites) return 0; /* never a private profile whose workers go unchecked */
  cef_request_context_t* context = p_cef_request_context_create_context(&settings, sites);
  if (!context) return 0;
  cef_scheme_handler_factory_t* factory = private_context_is_isolated(context)
      ? shim_home_private_factory_new() : NULL;
  if (factory) {
    cef_string_t scheme, domain;
    shim_set_str(&scheme, SHIM_UTF16_LITERAL("gormlin"), 7);
    shim_set_str(&domain, SHIM_UTF16_LITERAL("home"), 4);
    if (context->register_scheme_handler_factory(context, &scheme, &domain, factory)) {
      private_context = context;
      private_started = GetTickCount64();
      return 1;
    }
  }
  context->base.base.release(&context->base.base);
  return 0;
}

static unsigned int private_tabs(int include_pending) {
  unsigned int count = 0;
  for (shim_lifecycle_browser_t* e = shim_lifecycle_browsers; e; e = e->next) {
    if (e->kind == SHIM_CONTEXT_PRIVATE && !e->retired &&
        (e->handle > 0 || (include_pending && !e->popup_capacity_reserved))) count++;
  }
  return count;
}

void shim_private_context_created(int kind, int handle) {
  if (kind != SHIM_CONTEXT_PRIVATE || handle <= 0 || !private_context) return;
  unsigned int count = private_tabs(0);
  if (!private_peak_tabs) goCefPrivateSession(1, count, GetTickCount64() - private_started);
  if (count > private_peak_tabs) private_peak_tabs = count;
}

void shim_private_context_stop(void) {
  if (!private_context) return;
  cef_request_context_t* context = private_context;
  private_context = NULL;
  if (private_peak_tabs) goCefPrivateSession(0, private_peak_tabs, GetTickCount64() - private_started);
  private_peak_tabs = 0;
  context->base.base.release(&context->base.base);
}

void shim_private_context_prune(int kind) {
  if (kind == SHIM_CONTEXT_PRIVATE && private_context && !private_tabs(1)) shim_private_context_stop();
}

int shim_create_private_browser(void* parent, int x, int y, int w, int h,
                                const unsigned short* url, int len) {
  if (!shim_private_context_prepare()) return shim_creation_fail("private_context_unavailable");
  int handle = shim_create_private_page(parent, x, y, w, h, url, len);
  if (!handle) shim_private_context_prune(SHIM_CONTEXT_PRIVATE);
  return handle;
}
