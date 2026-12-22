#ifndef GORMLIN_SHIM_SITE_POLICY_H
#define GORMLIN_SHIM_SITE_POLICY_H

/* Site rules for agent-driven browsers. Go (site_policy.go) decides from
 * memory: no hook here resolves a name or waits for a lock on a CEF thread. */
enum {
  SHIM_SITE_NAVIGATION, SHIM_SITE_FRAME, SHIM_SITE_REDIRECT, SHIM_SITE_RESOURCE,
  SHIM_SITE_POPUP, SHIM_SITE_COMMIT, SHIM_SITE_WORKER
};
/* PENDING only answers a call that passed a callback: Go then owns that
 * callback reference and settles it once through shim_site_decide. */
enum { SHIM_SITE_ALLOW, SHIM_SITE_DENY, SHIM_SITE_PENDING };

/* While no agent drives a browser every hook returns without entering Go. */
void shim_site_set_active(int active);
void shim_site_decide(void* callback, int allow);
int shim_site_callbacks(void); /* callbacks Go or a posted settlement still owns */
int shim_site_frame_origins(int handle, unsigned long long token);

#ifdef CEF_SHIM_INTERNAL_H
#include "include/capi/cef_request_context_handler_capi.h"

/* Common prefix of every resource handler the site check runs from. */
typedef struct {
  int hop, browser_id, private_scope, loads;
  unsigned short initiator[512];
  int initiator_len;
} shim_site_request_t;
typedef struct {
  cef_resource_request_handler_t handler;
  shim_site_request_t site;
} shim_site_handler_t;

int shim_each_frame(cef_browser_t* browser, void (*visit)(cef_frame_t*, void*), void* arg);
int shim_site_active(void);
/* UI-thread hooks: 1 when the URL is refused. An undecided name is allowed
 * here; its request or commit is decided later. */
int shim_site_refused(cef_browser_t* browser, const cef_string_t* url, int hop);
int shim_site_request_refused(cef_browser_t* browser, cef_frame_t* frame,
                              cef_request_t* request, int is_redirect);
void shim_site_request_init(shim_site_handler_t* h, cef_browser_t* browser,
                            int hop, const cef_string_t* initiator);
/* A handler for a request with no receipts of its own; NULL when inactive. */
cef_resource_request_handler_t* shim_site_handler(cef_browser_t* browser,
    cef_frame_t* frame, int is_navigation, const cef_string_t* initiator);
void shim_site_install_request(cef_request_handler_t* request);

/* Requests no browser owns (service and shared workers) reach only their
 * request context's handler. browser_id names the one browser of a headless
 * agent context, 0 a profile shared by tabs. */
cef_resource_request_handler_t* shim_site_worker_request(cef_browser_t* browser,
    cef_frame_t* frame, cef_request_t* request, const cef_string_t* initiator,
    int private_scope, int browser_id);
cef_request_context_handler_t* shim_site_context_handler(int private_scope);
void shim_site_context_bind(cef_request_context_handler_t* handler, int browser_id);
#endif
#endif
