//go:build windows || darwin || linux

/* Renderer-process termination reporting (renderer crash handling).
 *
 * CEF reports a dead renderer through cef_request_handler_t's
 * on_render_process_terminated, on the browser-process UI thread. Without it
 * the host kept treating the handle as live: host-injected input and
 * renderer-owned reads were still admitted against a process that no longer
 * exists, so the operator saw a 5 s read timeout instead of the cause.
 *
 * This file only REPORTS. The typed refusal, the fence and the pending-read
 * cleanup are Go-side decisions (crash.go), so nothing here touches CEF state
 * from inside a crash callback: engine event callbacks return promptly and
 * schedule dependent work elsewhere.
 *
 * The cef_request_handler_t struct itself is allocated by shim_navigation.c
 * (its g_request is file-static). shim_render_crash_install fills in the one
 * remaining callback slot through the client's own getter — once, on the host
 * thread, from shim_client_init, before any browser exists.
 */

#include "shim_internal.h"
#include "shim_page_debug.h"

#define SHIM_TERM_TEXT_CAP 512

/* Writes value as a decimal UTF-16 run into buf, at most cap units; returns
 * the units written. Hand-rolled rather than snprintf+widen so this file needs
 * no stdio; INT_MIN is negated in a wider type before the unsigned cast. */
static int shim_write_decimal(unsigned short* buf, int cap, int value) {
  unsigned short digits[12];
  unsigned int mag;
  int count = 0, n = 0, i;
  int negative = (value < 0);
  mag = negative ? (unsigned int)(-(long long)value) : (unsigned int)value;
  do {
    digits[count++] = (unsigned short)('0' + (int)(mag % 10u));
    mag /= 10u;
  } while (mag != 0u && count < 11);
  if (negative && n < cap) buf[n++] = (unsigned short)'-';
  for (i = count - 1; i >= 0 && n < cap; i--) buf[n++] = digits[i];
  return n;
}

static void CEF_CALLBACK on_render_process_terminated(
    cef_request_handler_t* self, cef_browser_t* browser,
    cef_termination_status_t status, int error_code,
    const cef_string_t* error_string) {
  unsigned short buf[SHIM_TERM_TEXT_CAP];
  int n = 0, h = 0, bid = -1;
  size_t copy = 0;
  (void)self;
  if (browser != NULL && browser->get_identifier != NULL)
    bid = browser->get_identifier(browser);
  h = shim_table_find_by_browser_id(bid); /* UI thread only. */
  shim_page_debug_ui(browser, NULL, (shim_page_detail_t){.kind = PAGE_DEBUG_RENDER_GONE,
    .code = error_code, .status = status, .text = error_string});
#if defined(__APPLE__)
  shim_owner_forget(h);
#endif
  shim_shell_navigation(h); /* old renderer token may never speak again */
  /* Wire: str = "<error_code>|<error_string>", aux = cef_termination_status_t
   * — the same '|'-joined shape on_console_message uses (see shim.h). */
  n = shim_write_decimal(buf, SHIM_TERM_TEXT_CAP - 1, error_code);
  buf[n++] = (unsigned short)'|';
  shim_slot_t* slot = h > 0 ? shim_slot_get(h) : NULL;
  if (slot && slot->context_kind == SHIM_CONTEXT_CONTENT &&
      error_string != NULL && error_string->str != NULL &&
      error_string->length > 0) {
    copy = error_string->length;
    if (copy > (size_t)(SHIM_TERM_TEXT_CAP - n))
      copy = (size_t)(SHIM_TERM_TEXT_CAP - n);
    memcpy(buf + n, error_string->str, copy * sizeof(unsigned short));
    n += (int)copy;
  }
  /* handle 0 means the browser already left the slot table (a crash racing
   * close). The event is still emitted so the crash leaves a receipt rather
   * than being silently dropped; Go fences nothing for handle 0. */
  goCefEvent(h, SHIM_EV_RENDERGONE, buf, n, (int)status);
}

void shim_render_crash_install(cef_client_t* client) {
  cef_request_handler_t* req;
  if (client == NULL || client->get_request_handler == NULL) return;
  /* The getter TRANSFERS one reference (same C-API ownership rule documented
   * on get_display_handler in shim_handlers.c), so release it once the slot is
   * wired. The struct is shared by every browser this client serves. */
  req = client->get_request_handler(client);
  if (req == NULL) return;
  req->on_render_process_terminated = on_render_process_terminated;
  req->base.release(&req->base);
}
