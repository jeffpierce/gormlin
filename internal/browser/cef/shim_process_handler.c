//go:build windows || darwin || linux
#include "shim_internal.h"
#include "shim_webrtc.h"
static cef_browser_process_handler_t* g_bph;
extern cef_client_t* CEF_CALLBACK shim_extension_default_client(cef_browser_process_handler_t* self);

/* --- browser process handler: forwards pump scheduling to Go --- */

static void CEF_CALLBACK
on_schedule_message_pump_work(cef_browser_process_handler_t* self,
                              int64_t delay_ms) {
  (void)self;
  /* May be called from any CEF thread per the CEF docs; goCefSchedulePump
   * must itself be safe to call from any thread (Go-side concern, host.go).
   */
  goCefSchedulePump((long long)delay_ms);
}

#if defined(__APPLE__)
static void CEF_CALLBACK name_webrtc_rules(cef_browser_process_handler_t* self,
                                           cef_command_line_t* command_line) {
  (void)self;
  shim_rtc_shared_launch(command_line);
  command_line->base.release(&command_line->base);
}
#endif

cef_browser_process_handler_t* shim_browser_process_handler(void) {
  if (g_bph == NULL) {
    g_bph = (cef_browser_process_handler_t*)shim_rc_new(
        sizeof(cef_browser_process_handler_t));
    g_bph->on_schedule_message_pump_work = on_schedule_message_pump_work;
    g_bph->get_default_client = shim_extension_default_client;
#if defined(__APPLE__)
    g_bph->on_before_child_process_launch = name_webrtc_rules;
#endif
  }
  return g_bph;
}

cef_browser_process_handler_t* CEF_CALLBACK
shim_app_get_browser_process_handler(cef_app_t* self) {
  (void)self;
  /* Reference transfer on return -- see get_display_handler's comment. */
  cef_browser_process_handler_t* bph = shim_browser_process_handler();
  bph->base.add_ref(&bph->base);
  return bph;
}
