//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#ifdef _WIN32
#include "shim_child_process_windows.h"
#endif
#include "shim_read_render_private.h"

#include <stdio.h>

static read_context_slot_t g_contexts[READ_CONTEXT_SLOTS];
static unsigned long long g_context_sequence = 0;
unsigned short g_renderer_id[READ_TOKEN_CAP];
int g_renderer_len = 0;

int render_browser_id(cef_browser_t* browser) {
  return browser != NULL && browser->get_identifier != NULL
             ? browser->get_identifier(browser)
             : -1;
}

static int render_frame_id(cef_frame_t* frame, unsigned short* out) {
  cef_string_userfree_t value;
  size_t n;
  if (frame == NULL || frame->get_identifier == NULL) return 0;
  value = frame->get_identifier(frame);
  if (value == NULL) return 0;
  if (value->length > READ_FRAME_CAP) {
    if (p_cef_string_userfree_utf16_free != NULL)
      p_cef_string_userfree_utf16_free((void*)value);
    return -1;
  }
  n = value->length;
  if (n != 0) memcpy(out, value->str, n * sizeof(unsigned short));
  if (p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
  return (int)n;
}

static int render_same_frame(const read_context_slot_t* slot,
                             const unsigned short* frame, int length) {
  return slot != NULL && slot->frame_len == length &&
         (length == 0 || memcmp(slot->frame_id, frame,
                                (size_t)length * sizeof(unsigned short)) == 0);
}

static int render_context_same(cef_v8context_t* a, cef_v8context_t* b) {
  if (a == NULL || b == NULL || a->is_same == NULL) return 0;
  /* CAPI refptr arguments transfer one reference to the callee. */
  b->base.add_ref(&b->base);
  return a->is_same(a, b);
}

static read_context_slot_t* render_find(int browser_id,
                                        const unsigned short* frame, int len,
                                        cef_v8context_t* context) {
  int i;
  for (i = 0; i < READ_CONTEXT_SLOTS; i++) {
    if (g_contexts[i].used && g_contexts[i].browser_id == browser_id &&
        render_same_frame(&g_contexts[i], frame, len) && context != NULL &&
        render_context_same(context, g_contexts[i].context))
      return &g_contexts[i];
  }
  return NULL;
}

void render_renderer_id(void) {
#if defined(_WIN32) && !defined(__APPLE__)
  FILETIME created, exited, kernel, user;
  HANDLE process = GetCurrentProcess();
  unsigned long long stamp;
  if (g_renderer_len != 0) return;
  memset(&created, 0, sizeof(created));
  if (!GetProcessTimes(process, &created, &exited, &kernel, &user)) return;
  stamp = ((unsigned long long)created.dwHighDateTime << 32) |
          created.dwLowDateTime;
  if (stamp == 0) return;
  g_renderer_len = _snwprintf_s((wchar_t*)g_renderer_id, READ_TOKEN_CAP,
                                _TRUNCATE, L"%lu:%llu",
                                (unsigned long)GetCurrentProcessId(), stamp);
  if (g_renderer_len < 0) g_renderer_len = 0;
#else
  char id[READ_TOKEN_CAP];
  struct timespec ts;
  int n, i;
  if (g_renderer_len != 0) return;
  clock_gettime(CLOCK_MONOTONIC, &ts);
  n = snprintf(id, sizeof(id), "%lu:%llu", (unsigned long)getpid(),
               (unsigned long long)ts.tv_sec * 1000000000u + ts.tv_nsec);
  if (n <= 0 || n >= READ_TOKEN_CAP) return;
  for (i = 0; i < n; i++) g_renderer_id[i] = (unsigned short)id[i];
  g_renderer_len = n;
#endif
}

static void render_send_lifecycle(cef_frame_t* frame, int phase, int bid,
                                  const unsigned short* frame_id,
                                  int frame_len, const unsigned short* context,
                                  int context_len) {
  cef_process_message_t* message =
      shim_read_message("gormlin.read.context.v1", 5);
  cef_list_value_t* list;
  if (message == NULL || message->get_argument_list == NULL) return;
  list = message->get_argument_list(message);
  if (list == NULL) {
    message->base.release(&message->base);
    return;
  }
  list->set_int(list, 0, phase);
  list->set_int(list, 1, bid);
  shim_read_set_text(list, 2, frame_id, frame_len);
  shim_read_set_text(list, 3, g_renderer_id, g_renderer_len);
  shim_read_set_text(list, 4, context, context_len);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
}

void render_send_result(cef_frame_t* frame, const unsigned short* op,
                               int op_len, int ok, int bid,
                               const unsigned short* frame_id, int frame_len,
                               const unsigned short* context, int context_len,
                               const unsigned short* value, int value_len,
                               const char* error) {
  cef_process_message_t* message = shim_read_message("gormlin.read.result.v1", 8);
  cef_list_value_t* list;
  unsigned short error16[64];
  int error_len = 0, i;
  if (message == NULL || message->get_argument_list == NULL) return;
  list = message->get_argument_list(message);
  if (list == NULL) {
    message->base.release(&message->base);
    return;
  }
  if (error != NULL) {
    size_t n = strlen(error);
    if (n > 63) n = 63;
    for (i = 0; i < (int)n; i++) error16[i] = (unsigned short)error[i];
    error_len = (int)n;
  }
  list->set_int(list, 0, ok ? 1 : 0);
  list->set_int(list, 1, bid);
  shim_read_set_text(list, 2, op, op_len);
  shim_read_set_text(list, 3, frame_id, frame_len);
  shim_read_set_text(list, 4, g_renderer_id, g_renderer_len);
  shim_read_set_text(list, 5, context, context_len);
  shim_read_set_text(list, 6, value, value_len);
  shim_read_set_text(list, 7, error16, error_len);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
}

/* The page is the frame's main world. Chrome-style extensions run content
   scripts in isolated worlds that also report a created context; tracking one
   as the page replaced the real page context (WebMCP saw 1 tool instead of 2
   and dropped the page's tool list as context_not_live). */
static int render_is_main_world(cef_frame_t* frame, cef_v8context_t* context) {
  cef_v8context_t* main;
  int same;
  if (frame->get_v8_context == NULL) return 0;
  main = frame->get_v8_context(frame);
  if (main == NULL) return 0;
  same = render_context_same(context, main);
  main->base.release(&main->base);
  return same;
}

static void render_context_created_impl(
    cef_render_process_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_v8context_t* context) {
  unsigned short frame_id[READ_FRAME_CAP], context_id[READ_TOKEN_CAP];
  int bid, frame_len, i, slot = -1;
  (void)self;
  shim_branding_render_created(browser, frame, context);
  if (frame == NULL || frame->is_main == NULL || !frame->is_main(frame) ||
      context == NULL || !render_is_main_world(frame, context)) return;
  render_renderer_id();
  if (g_renderer_len == 0) return;
  bid = render_browser_id(browser);
  frame_len = render_frame_id(frame, frame_id);
  if (frame_len < 0) return;
  for (i = 0; i < READ_CONTEXT_SLOTS; i++) {
    if (!g_contexts[i].used) {
      slot = i;
      break;
    }
  }
  if (slot < 0) return;
  g_context_sequence++;
#if defined(_WIN32) && !defined(__APPLE__)
  _snwprintf_s((wchar_t*)context_id, READ_TOKEN_CAP, _TRUNCATE, L"%llu",
               g_context_sequence);
#else
  {
    char id[READ_TOKEN_CAP];
    int n = snprintf(id, sizeof(id), "%llu", g_context_sequence);
    if (n <= 0 || n >= READ_TOKEN_CAP) return;
    for (i = 0; i < n; i++) context_id[i] = (unsigned short)id[i];
    context_id[n] = 0;
  }
#endif
  g_contexts[slot].used = 1;
  g_contexts[slot].browser_id = bid;
  g_contexts[slot].frame_len = frame_len;
  g_contexts[slot].context_len = shim_utf16_length(context_id);
  memcpy(g_contexts[slot].frame_id, frame_id,
         (size_t)frame_len * sizeof(unsigned short));
  memcpy(g_contexts[slot].context_id, context_id,
         (size_t)g_contexts[slot].context_len * sizeof(unsigned short));
  g_contexts[slot].context = context;
  context->base.add_ref(&context->base);
  shim_input_observe_install(browser, &g_contexts[slot]);
  render_send_lifecycle(frame, 1, bid, frame_id, frame_len, context_id,
                        g_contexts[slot].context_len);
  shim_webmcp_render_created(browser, frame, context,
                             g_contexts[slot].context_id,
                             g_contexts[slot].context_len);
  shim_shell_render_created(browser, frame, context);
}

static void render_context_released_impl(
    cef_render_process_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_v8context_t* context) {
  int bid = render_browser_id(browser), i;
  (void)self;
  shim_webmcp_render_released(browser, context);
  for (i = 0; i < READ_CONTEXT_SLOTS; i++) {
    read_context_slot_t* slot = &g_contexts[i];
    if (!slot->used || slot->browser_id != bid ||
        !render_context_same(context, slot->context)) continue;
    if (frame != NULL && frame->send_process_message != NULL)
      render_send_lifecycle(frame, 2, bid, slot->frame_id, slot->frame_len,
                            slot->context_id, slot->context_len);
    if (slot->input_observer != NULL)
      slot->input_observer->base.release(&slot->input_observer->base);
    slot->context->base.release(&slot->context->base);
    memset(slot, 0, sizeof(*slot));
    break;
  }
}

static void release_context_args(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context) {
  if (context != NULL) context->base.release(&context->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

static void CEF_CALLBACK render_context_created(cef_render_process_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_v8context_t* context) {
#ifdef _WIN32
  static volatile LONG witnessed_context;
  if (InterlockedExchange(&witnessed_context, 1) == 0)
    shim_windows_sandbox_phase("renderer_first_context_created");
#endif
  render_context_created_impl(self, browser, frame, context);
  release_context_args(browser, frame, context);
}

static void CEF_CALLBACK render_context_released(cef_render_process_handler_t* self,
    cef_browser_t* browser, cef_frame_t* frame, cef_v8context_t* context) {
  render_context_released_impl(self, browser, frame, context);
  release_context_args(browser, frame, context);
}

int render_get_actual(cef_browser_t* browser, cef_frame_t* frame,
                             cef_v8context_t** context, read_context_slot_t** slot,
                             unsigned short* frame_id, int* frame_len) {
  int bid = render_browser_id(browser);
  *frame_len = render_frame_id(frame, frame_id);
  if (*frame_len < 0) {
    *context = NULL;
    *slot = NULL;
    return 0;
  }
  *context = frame->get_v8_context != NULL ? frame->get_v8_context(frame) : NULL;
  *slot = render_find(bid, frame_id, *frame_len, *context);
  return *slot != NULL && *context != NULL && (*context)->is_valid != NULL &&
         (*context)->is_valid(*context);
}

#ifdef _WIN32
static void CEF_CALLBACK render_web_kit_initialized(cef_render_process_handler_t* self) {
  (void)self;
  shim_windows_sandbox_phase("renderer_web_kit_initialized");
}
#endif

static cef_render_process_handler_t* g_render_handler;

void shim_read_render_init(void) {
  if (g_render_handler != NULL) return;
  g_render_handler = (cef_render_process_handler_t*)shim_rc_new(
      sizeof(*g_render_handler));
  if (g_render_handler == NULL) return;
#ifdef _WIN32
  g_render_handler->on_web_kit_initialized = render_web_kit_initialized;
#endif
  g_render_handler->on_context_created = render_context_created;
  g_render_handler->on_context_released = render_context_released;
  g_render_handler->on_process_message_received = shim_read_render_message;
  g_render_handler->on_browser_created = shim_webmcp_on_browser_created;
  g_render_handler->on_browser_destroyed = shim_webmcp_on_browser_destroyed;
}

cef_render_process_handler_t* CEF_CALLBACK shim_read_get_render_process_handler(
    cef_app_t* self) {
  (void)self;
  shim_read_render_init();
  if (g_render_handler != NULL)
    g_render_handler->base.add_ref(&g_render_handler->base);
  return g_render_handler;
}
