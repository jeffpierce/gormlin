#ifndef GORMLIN_SHIM_WEBRTC_H
#define GORMLIN_SHIM_WEBRTC_H

/* WebRTC opens connections no request callback sees, so a page under an
 * agent's site rules must not get RTCPeerConnection at all. The browser process
 * decides per browser (shim_webrtc_browser.c). The renderer hides the
 * constructor when it creates a document's main world, before page script
 * (shim_webrtc_render.c). Both read one table in memory every renderer maps as
 * it starts (shim_webrtc_shared.c), so a rule holds the moment it is written.
 *
 * A document made without the rule can have kept the constructor or a live
 * connection, which nothing can take back. Those are reported, never patched
 * up: the agent is kept off them (cmd/gormlin/browser_site_webrtc.go). Copies
 * in the back/forward cache are thrown out while the rule holds. */
enum {
  SHIM_RTC_ALLOW,
  SHIM_RTC_DENY, /* every new document */
  SHIM_RTC_PAGE  /* driving ended: frames of the page it left behind only */
};

/* Go's calls, UI thread. nonce 0 marks a check the host did not ask for. */
int shim_rtc_set(int browser_id, int rule);
int shim_rtc_rule(int browser_id);
int shim_rtc_check(int browser_id, int neutralise, unsigned long long nonce); /* frames asked */
int shim_rtc_unsettled(int browser_id); /* unruled documents that may still be cached */
/* While no agent has site rules, renderers only look for this, and seldom. */
void shim_rtc_arm(int armed);
#define SHIM_RTC_IDLE_MS 5000

/* Browser process, around CEF's life; a child, before its sandbox closes. */
#define SHIM_RTC_SWITCH "gormlin-rtc"
#define SHIM_RTC_SWITCH_W L"gormlin-rtc"
void shim_rtc_shared_create(void);
void shim_rtc_shared_remove(void);
int shim_rtc_shared_open(const char* base);
int shim_rtc_shared_open_from_command_line(void); /* Windows */

#ifdef CEF_SHIM_INTERNAL_H
#include "include/capi/cef_command_line_capi.h"
/* An entry is browser_id*4 + a rule, 0 when free. */
typedef struct { LONG armed; LONG rules[256]; } shim_rtc_rules_t;
/* Every main document made without the rule: browser_id*4, + 1 once made
 * harmless. Its renderer renews beat (milliseconds, wrapping) twice a second;
 * an old one belongs to a renderer that is gone. */
#define SHIM_RTC_BEAT_MS 500
#define SHIM_RTC_DEAD_MS 4000
typedef struct { struct { LONG doc, beat; } docs[2048]; } shim_rtc_docs_t;
extern shim_rtc_rules_t* shim_rtc_rules;
extern shim_rtc_docs_t* shim_rtc_docs;
void shim_rtc_shared_launch(cef_command_line_t* line);

static inline int shim_rtc_claim(LONG* at, LONG value) {
#if defined(_WIN32)
  return InterlockedCompareExchange(at, value, 0) == 0;
#else
  LONG empty = 0;
  return __atomic_compare_exchange_n(at, &empty, value, 0, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE);
#endif
}
static inline int shim_rtc_armed(void) {
  return shim_rtc_rules != NULL && *(volatile LONG*)&shim_rtc_rules->armed != 0;
}
static inline int shim_rtc_lookup(int browser_id) { /* -1 when nothing is written */
  for (int i = 0; shim_rtc_rules != NULL && i < 256; i++) {
    LONG v = *(volatile LONG*)&shim_rtc_rules->rules[i]; /* mapped read only in a renderer */
    if (v >> 2 == browser_id) return (int)(v & 3);
  }
  return -1;
}

/* gormlin.rtc.v1 arguments: op, value, nonce high, nonce low. */
#define SHIM_RTC_MESSAGE "gormlin.rtc.v1"
/* In a popup's extra_info: the browser that opened it. */
#define SHIM_RTC_OPENER SHIM_UTF16_LITERAL("gormlin_opener")
#define SHIM_RTC_OPENER_LEN 14
enum { SHIM_RTC_CHECK = 1, SHIM_RTC_STATUS, SHIM_RTC_ATTEMPT };
enum { SHIM_RTC_LOOK, SHIM_RTC_NEUTRALISE, SHIM_RTC_TRUST }; /* CHECK's value */

static inline int shim_rtc_send(cef_frame_t* frame, cef_process_id_t to, int op,
                                int value, unsigned long long nonce) {
  cef_process_message_t* message = shim_read_message(SHIM_RTC_MESSAGE, 4);
  cef_list_value_t* list = message != NULL ? message->get_argument_list(message) : NULL;
  if (list == NULL) {
    if (message != NULL) message->base.release(&message->base);
    return 0;
  }
  list->set_int(list, 0, op);
  list->set_int(list, 1, value);
  list->set_int(list, 2, (int)(unsigned int)(nonce >> 32));
  list->set_int(list, 3, (int)(unsigned int)nonce);
  list->base.release(&list->base);
  frame->send_process_message(frame, to, message);
  return 1;
}
static inline int shim_rtc_receive(cef_process_message_t* message, int args[4],
                                   unsigned long long* nonce) {
  cef_list_value_t* list;
  int i, ok = 1;
  if (!shim_read_name_is(message, SHIM_RTC_MESSAGE)) return 0;
  list = message->get_argument_list(message);
  for (i = 0; i < 4; i++) ok = ok && shim_read_arg_int(list, (size_t)i, &args[i]);
  if (list != NULL) list->base.release(&list->base);
  if (ok) *nonce = (unsigned long long)(unsigned int)args[2] << 32 | (unsigned int)args[3];
  return ok;
}

/* Browser process, UI thread. */
void shim_rtc_popup(cef_browser_t* opener, cef_dictionary_value_t** extra);
void shim_rtc_created(shim_lifecycle_browser_t* entry);
void shim_rtc_forget(int browser_id);
void shim_rtc_navigating(cef_browser_t* browser, cef_request_t* request);
void shim_rtc_loaded(cef_browser_t* browser);
void shim_rtc_committed(cef_browser_t* browser);
void CEF_CALLBACK shim_rtc_frame_attached(cef_frame_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, int reattached);
int shim_rtc_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);

/* Renderer process, main thread. */
extern int (*p_cef_post_delayed_task)(cef_thread_id_t, struct _cef_task_t*, int64_t);
void shim_rtc_render_browser(int browser_id, cef_dictionary_value_t* extra); /* extra borrowed */
void shim_rtc_render_browser_gone(int browser_id);
void shim_rtc_render_created(cef_browser_t* browser, cef_frame_t* frame, cef_v8context_t* context);
void shim_rtc_render_released(cef_v8context_t* context);
int shim_rtc_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);
#endif
#endif
