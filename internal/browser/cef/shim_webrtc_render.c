//go:build windows || darwin || linux

/* The renderer's half of the WebRTC rule (shim_webrtc.h). Main thread. */
#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_webrtc.h"
#include "include/capi/cef_task_capi.h"

int (*p_cef_post_delayed_task)(cef_thread_id_t, struct _cef_task_t*, int64_t);

typedef struct popup {
  struct popup* next;
  int browser_id, opener, refs;
} popup_t;
typedef struct document {
  struct document* next;
  int browser_id, main, ruled, frame_len, slot; /* slot in shim_rtc_docs, -1 none */
  unsigned short* frame_id;
  cef_v8context_t* context;
  cef_v8value_t* control; /* NULL for an unruled frame: asked for when needed */
} document_t;

static popup_t* popups;
static document_t* documents;
static int left_browser; /* its page after the one driving left is showing */
static int beating;
/* mode 1 hides the constructor now. The function it returns does so later, and
 * holds a connection that never connects: Chromium keeps no page with one in
 * its back/forward cache. Everything the page could replace is taken first. */
static const char k_script[] =
    "(function(mode,attempt){'use strict';"
    "var G=globalThis,N=G.RTCPeerConnection,X=Proxy,def=Object.defineProperty,has=Reflect.has,"
    "E=G.DOMException,told=0,hold=null,P=null;"
    "if(typeof N!=='function')return function(){return 1};"
    "function put(o,k){def(o,k,{__proto__:null,value:P,writable:true,configurable:true})}"
    "function hide(){if(P)return 1;"
    "P=new X(N,{__proto__:null,construct:function(){if(!told){told=1;attempt()}"
    "throw new E('WebRTC is blocked by your site rules.','NotAllowedError')}});"
    "put(N.prototype,'constructor');put(G,'RTCPeerConnection');"
    "if(has(G,'webkitRTCPeerConnection'))put(G,'webkitRTCPeerConnection');return 1}"
    "if(mode===1)hide();"
    "return function(late){if(late===1&&!hold)hold=new N();if(late)hide();return P?1:0}})";

static int rule_of(int browser_id) {
  int rule = shim_rtc_lookup(browser_id);
  if (rule >= 0) return rule;
  for (popup_t* p = popups; p; p = p->next)
    if (p->browser_id == browser_id) return rule_of(p->opener) == SHIM_RTC_DENY ? SHIM_RTC_DENY : SHIM_RTC_ALLOW;
  return SHIM_RTC_ALLOW;
}

static void mark(document_t* d, int harmless) {
  shim_life_atomic_store(&shim_rtc_docs->docs[d->slot].beat, (LONG)GetTickCount64());
  if (harmless) shim_life_atomic_store(&shim_rtc_docs->docs[d->slot].doc, (LONG)(d->browser_id * 4 + 1));
}

static void publish(document_t* d) {
  for (int i = 0; shim_rtc_docs != NULL && i < 2048 && d->slot < 0; i++) {
    if (shim_life_atomic_load(&shim_rtc_docs->docs[i].doc) != 0) continue;
    /* Before the claim: the browser drops a claimed entry with an old beat. */
    shim_life_atomic_store(&shim_rtc_docs->docs[i].beat, (LONG)GetTickCount64());
    if (shim_rtc_claim(&shim_rtc_docs->docs[i].doc, (LONG)(d->browser_id * 4))) d->slot = i;
  }
}
/* --- the script --- */

static int CEF_CALLBACK attempted(cef_v8handler_t* self, const cef_string_t* name,
    cef_v8value_t* object, size_t count, cef_v8value_t* const* values,
    cef_v8value_t** result, cef_string_t* exception) {
  cef_v8context_t* current = p_cef_v8context_get_current_context();
  cef_frame_t* frame = current != NULL ? current->get_frame(current) : NULL;
  (void)self; (void)name; (void)exception;
  if (frame != NULL) {
    shim_rtc_send(frame, PID_BROWSER, SHIM_RTC_ATTEMPT, 1, 0);
    frame->base.release(&frame->base);
  }
  if (current != NULL) current->base.release(&current->base);
  if (result != NULL) *result = p_cef_v8value_create_undefined();
  if (object != NULL) object->base.release(&object->base);
  for (size_t i = 0; i < count; i++) if (values[i] != NULL) values[i]->base.release(&values[i]->base);
  return 1;
}

static cef_v8value_t* call(document_t* d, cef_v8value_t* function, int mode, cef_v8value_t* second) {
  cef_v8value_t* args[2] = {p_cef_v8value_create_int(mode), second};
  d->context->base.add_ref(&d->context->base);
  cef_v8value_t* out = function->execute_function_with_context(
      function, d->context, NULL, second != NULL ? 2 : 1, args);
  if (out == NULL && function->has_exception(function)) function->clear_exception(function);
  return out;
}

static void install(document_t* d, int mode) {
  static unsigned short code16[sizeof(k_script)];
  cef_string_t code, url, name;
  cef_v8value_t *factory = NULL, *native;
  cef_v8exception_t* error = NULL;
  cef_v8handler_t* handler = (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  if (handler == NULL) return;
  handler->execute = attempted;
  if (!d->context->enter(d->context)) { handler->base.release(&handler->base); return; }
  for (size_t i = 0; i < sizeof(k_script); i++) code16[i] = (unsigned char)k_script[i];
  shim_set_str(&code, code16, (int)sizeof(k_script) - 1);
  memset(&url, 0, sizeof(url));
  shim_set_str(&name, SHIM_UTF16_LITERAL("attempt"), 7);
  native = p_cef_v8value_create_function(&name, handler); /* consumes handler */
  if (native != NULL && d->context->eval(d->context, &code, &url, 1, &factory, &error) &&
      factory != NULL && factory->is_function(factory)) {
    d->control = call(d, factory, mode, native); /* consumes native */
    native = NULL;
  }
  if (native != NULL) native->base.release(&native->base);
  if (factory != NULL) factory->base.release(&factory->base);
  if (error != NULL) error->base.release(&error->base);
  d->context->exit(d->context);
}

/* Runs in the document whatever its state. In a cached one Chromium runs
 * nothing and throws the document out, which is as good. */
static int control(document_t* d, int late) {
  int ok = 0;
  if (d->control == NULL || !d->control->is_function(d->control)) return 0;
  if (!d->context->enter(d->context)) return 0;
  cef_v8value_t* out = call(d, d->control, late, NULL);
  if (out != NULL) {
    ok = out->is_int(out) && out->get_int_value(out) == 1;
    out->base.release(&out->base);
  }
  d->context->exit(d->context);
  return ok;
}

/* --- watching for the rule while unruled documents exist --- */

static void beat_later(void);
static void CEF_CALLBACK beat(cef_task_t* self) {
  int unruled = 0, armed = shim_rtc_armed();
  (void)self;
  beating = 0;
  for (document_t *d = documents, *next; d; d = next) {
    next = d->next;
    if (!d->main || d->ruled) continue;
    unruled = 1;
    if (!armed) continue;
    if (d->slot < 0) publish(d);
    if (rule_of(d->browser_id) == SHIM_RTC_DENY) {
      control(d, 1);
      if (d->slot >= 0) mark(d, 1);
    } else if (d->slot >= 0) {
      mark(d, 0);
    } else {
      control(d, 0); /* the host cannot see it, so it may not be cached */
    }
  }
  if (unruled) beat_later();
}

static void beat_later(void) {
  if (beating || p_cef_post_delayed_task == NULL) return;
  cef_task_t* task = (cef_task_t*)shim_rc_new(sizeof(*task));
  if (task == NULL) return;
  task->execute = beat;
  beating = p_cef_post_delayed_task(TID_RENDERER, task, shim_rtc_armed() ? SHIM_RTC_BEAT_MS : SHIM_RTC_IDLE_MS);
}
/* --- CEF's callbacks --- */

void shim_rtc_render_browser(int browser_id, cef_dictionary_value_t* extra) {
  cef_string_t key;
  popup_t* p = popups;
  shim_set_str(&key, SHIM_RTC_OPENER, SHIM_RTC_OPENER_LEN);
  if (extra == NULL || extra->get_type(extra, &key) != VTYPE_INT) return;
  while (p != NULL && p->browser_id != browser_id) p = p->next;
  if (p == NULL) {
    p = (popup_t*)calloc(1, sizeof(*p));
    if (p == NULL) return;
    p->browser_id = browser_id;
    p->opener = extra->get_int(extra, &key);
    p->next = popups;
    popups = p;
  }
  p->refs++;
}

void shim_rtc_render_browser_gone(int browser_id) {
  for (popup_t** at = &popups; *at; at = &(*at)->next)
    if ((*at)->browser_id == browser_id) {
      popup_t* p = *at;
      if (--p->refs == 0) { *at = p->next; free(p); }
      return;
    }
}

void shim_rtc_render_created(cef_browser_t* browser, cef_frame_t* frame, cef_v8context_t* context) {
  unsigned short id[READ_FRAME_CAP];
  int rule, bid = render_browser_id(browser);
  document_t* d;
  if (bid <= 0 || frame == NULL || context == NULL || !render_is_main_world(frame, context) ||
      shim_webmcp_browser_kind(browser) == WEBMCP_KIND_SHELL) return;
  d = (document_t*)calloc(1, sizeof(*d));
  if (d == NULL) return;
  d->browser_id = bid;
  d->main = frame->is_main(frame);
  d->slot = -1;
  d->frame_len = render_frame_id(frame, id);
  if (d->frame_len > 0 && (d->frame_id = (unsigned short*)malloc((size_t)d->frame_len * 2)) != NULL)
    memcpy(d->frame_id, id, (size_t)d->frame_len * 2);
  d->context = context;
  context->base.add_ref(&context->base);
  d->next = documents;
  documents = d;
  rule = rule_of(bid);
  /* The host lifts PAGE once the next page is there. This page's own frames
   * may come first. */
  if (d->main) left_browser = rule == SHIM_RTC_PAGE ? bid : left_browser == bid ? 0 : left_browser;
  if (rule == SHIM_RTC_DENY || (rule == SHIM_RTC_PAGE && left_browser != bid)) {
    install(d, 1);
    d->ruled = control(d, 0);
  } else if (d->main) {
    install(d, 0);
    if (shim_rtc_armed()) publish(d);
    beat_later();
  }
}
void shim_rtc_render_released(cef_v8context_t* context) {
  if (context == NULL) return;
  for (document_t** at = &documents; *at; at = &(*at)->next) {
    document_t* d = *at;
    d->context->base.add_ref(&d->context->base); /* is_same consumes it */
    if (!context->is_same(context, d->context)) continue;
    *at = d->next;
    if (d->slot >= 0) shim_life_atomic_store(&shim_rtc_docs->docs[d->slot].doc, 0);
    if (d->control != NULL) d->control->base.release(&d->control->base);
    d->context->base.release(&d->context->base);
    free(d->frame_id);
    free(d);
    return;
  }
}

static int check(cef_browser_t* browser, cef_frame_t* frame, int op) {
  unsigned short id[READ_FRAME_CAP];
  int n = render_frame_id(frame, id), bid = render_browser_id(browser), ruled = 1;
  for (document_t* d = documents; d; d = d->next) {
    if (d->browser_id != bid || d->ruled || d->frame_len != n || d->frame_id == NULL ||
        memcmp(d->frame_id, id, (size_t)n * 2) != 0) continue;
    if (op != SHIM_RTC_LOOK) {
      if (d->control == NULL) install(d, 0);
      int hidden = control(d, op == SHIM_RTC_TRUST ? 2 : 1);
      if (d->slot >= 0) mark(d, 1);
      if (op == SHIM_RTC_TRUST) d->ruled = hidden;
    }
    ruled = ruled && d->ruled;
  }
  return ruled;
}

int shim_rtc_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  int args[4];
  unsigned long long nonce;
  if (source != PID_BROWSER || browser == NULL || frame == NULL ||
      !shim_rtc_receive(message, args, &nonce)) return 0;
  shim_rtc_send(frame, PID_BROWSER, SHIM_RTC_STATUS, check(browser, frame, args[1]), nonce);
  return 1;
}
