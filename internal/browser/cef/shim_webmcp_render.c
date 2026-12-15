//go:build windows || darwin || linux

/* WebMCP in the renderer process: remember each browser's kind and script from
 * its extra_info, install the polyfill in page main-frame contexts, and carry
 * the polyfill's posts to the browser process. The page-facing post function
 * enforces the type table and caps; nothing here parses a body. */

#include "shim_internal.h"
#include "shim_page_canvas_bridge.h"
#include "shim_branding.h"
#include "shim_read_render_private.h"
#include "shim_webmcp_render_private.h"

extern void shim_branding_render_retire(int browser_id);

static wm_browser_t g_wm_browsers[WEBMCP_BROWSER_SLOTS];
static int g_wm_browser_overflow = 0;
wm_context_t g_wm_contexts[WEBMCP_CONTEXT_SLOTS];

static void wm_free_user(cef_string_userfree_t value) {
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
}

static wm_browser_t* wm_find_browser(int browser_id) {
  int i;
  for (i = 0; i < WEBMCP_BROWSER_SLOTS; i++)
    if (g_wm_browsers[i].refs && g_wm_browsers[i].browser_id == browser_id)
      return &g_wm_browsers[i];
  return NULL;
}

int shim_webmcp_browser_kind(cef_browser_t* browser) {
  wm_browser_t* b = wm_find_browser(render_browser_id(browser));
  return b != NULL ? b->kind : 0;
}

void CEF_CALLBACK shim_webmcp_on_browser_created(
    cef_render_process_handler_t* self, cef_browser_t* browser,
    cef_dictionary_value_t* extra_info) {
  cef_string_t key;
  wm_browser_t* slot = NULL;
  int i, kind = 0, bid = render_browser_id(browser);
  (void)self;
  if (extra_info != NULL && bid >= 0) {
    shim_set_str(&key, SHIM_UTF16_LITERAL("gormlin_kind"), 12);
    if (extra_info->get_type(extra_info, &key) == VTYPE_INT)
      kind = extra_info->get_int(extra_info, &key);
  }
  slot = wm_find_browser(bid);
  if (slot != NULL) {
    slot->refs++;
  } else if (kind != 0) {
    for (i = 0; i < WEBMCP_BROWSER_SLOTS && slot == NULL; i++)
      if (!g_wm_browsers[i].refs) slot = &g_wm_browsers[i];
    if (slot == NULL) {
      g_wm_browser_overflow++;
    } else {
      memset(slot, 0, sizeof(*slot));
      slot->refs = 1;
      slot->browser_id = bid;
      slot->kind = kind;
      shim_set_str(&key, SHIM_UTF16_LITERAL("gormlin_script"), 14);
      if (kind == WEBMCP_KIND_PAGE &&
          extra_info->get_type(extra_info, &key) == VTYPE_STRING) {
        cef_string_userfree_t text = extra_info->get_string(extra_info, &key);
        if (text != NULL && text->length > 0 && text->length <= WEBMCP_CAP_SCRIPT) {
          slot->script = (unsigned short*)malloc(text->length * sizeof(unsigned short));
          if (slot->script != NULL) {
            memcpy(slot->script, text->str, text->length * sizeof(unsigned short));
            slot->script_len = (int)text->length;
          }
        }
        wm_free_user(text);
      }
    }
  }
  if (kind == WEBMCP_KIND_PAGE)
    (void)shim_branding_page_from_extra_info(browser, extra_info);
  if (extra_info != NULL) extra_info->base.release(&extra_info->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

void CEF_CALLBACK shim_webmcp_on_browser_destroyed(
    cef_render_process_handler_t* self, cef_browser_t* browser) {
  wm_browser_t* b = wm_find_browser(render_browser_id(browser));
  (void)self;
  shim_branding_render_retire(render_browser_id(browser));
  if (b != NULL && --b->refs == 0) {
    free(b->script);
    memset(b, 0, sizeof(*b));
  }
  if (browser != NULL) browser->base.release(&browser->base);
}

static void wm_set_ascii(cef_list_value_t* list, size_t index, const char* text) {
  unsigned short wide[96];
  int n = 0;
  while (text != NULL && text[n] != 0 && n < 95) {
    wide[n] = (unsigned short)(unsigned char)text[n];
    n++;
  }
  shim_read_set_text(list, index, wide, n);
}

void shim_webmcp_notify(cef_frame_t* frame, const unsigned short* context_id,
                        int context_len, int event, const char* cause,
                        const unsigned short* detail, int detail_len) {
  cef_process_message_t* message;
  cef_list_value_t* list;
  if (frame == NULL || frame->send_process_message == NULL) return;
  message = shim_read_message("gormlin.webmcp.native.v1", 5);
  if (message == NULL) return;
  list = message->get_argument_list(message);
  if (list == NULL) {
    message->base.release(&message->base);
    return;
  }
  if (detail_len > 128) detail_len = 128;
  shim_read_set_text(list, 0, g_renderer_id, g_renderer_len);
  shim_read_set_text(list, 1, context_id, context_len);
  list->set_int(list, 2, event);
  wm_set_ascii(list, 3, cause);
  shim_read_set_text(list, 4, detail, detail_len);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
}

static int wm_same_context(cef_v8context_t* a, cef_v8context_t* b) {
  if (a == NULL || b == NULL || a->is_same == NULL) return 0;
  b->base.add_ref(&b->base); /* is_same consumes the argument's reference */
  return a->is_same(a, b);
}

wm_context_t* shim_webmcp_find_context(cef_v8context_t* context) {
  int i;
  for (i = 0; i < WEBMCP_CONTEXT_SLOTS; i++)
    if (g_wm_contexts[i].used && wm_same_context(context, g_wm_contexts[i].context))
      return &g_wm_contexts[i];
  return NULL;
}

/* The function the polyfill calls as nativePost(type, body). Both must be
 * strings, the type must be in the table and the body within that type's cap;
 * anything else throws, sends nothing and leaves a native.v1 "refused" receipt
 * (at most 8 per context, so a looping page cannot flood the channel). */
static int CEF_CALLBACK wm_post_execute(cef_v8handler_t* self,
    const cef_string_t* name, cef_v8value_t* object, size_t count,
    cef_v8value_t* const* values, cef_v8value_t** result,
    cef_string_t* exception) {
  cef_v8context_t* current = p_cef_v8context_get_current_context();
  cef_frame_t* frame = NULL;
  wm_context_t* entry;
  cef_string_userfree_t type = NULL, body = NULL;
  cef_process_message_t* message = NULL;
  cef_list_value_t* list = NULL;
  int cap = -1, sent = 0;
  const char* cause = "malformed";
  (void)self; (void)name;
  if (result != NULL) *result = p_cef_v8value_create_undefined();
  entry = current != NULL ? shim_webmcp_find_context(current) : NULL;
  if (entry == NULL) { cause = "unknown_context"; goto done; }
  if (count != 2 || values == NULL || values[0] == NULL || values[1] == NULL ||
      !values[0]->is_string(values[0]) || !values[1]->is_string(values[1])) goto done;
  type = values[0]->get_string_value(values[0]);
  body = values[1]->get_string_value(values[1]);
  if (type == NULL) goto done;
  cap = shim_webmcp_type_cap((const unsigned short*)type->str, (int)type->length);
  if (cap < 0) { cause = "bad_type"; goto done; }
  if (body != NULL && body->length > (size_t)cap) { cause = "body_too_large"; goto done; }
  frame = current->get_frame(current);
  message = shim_read_message("gormlin.webmcp.in.v1", 4);
  if (frame == NULL || message == NULL) { cause = "no_frame"; goto done; }
  list = message->get_argument_list(message);
  if (list == NULL) { cause = "no_frame"; goto done; }
  shim_read_set_text(list, 0, g_renderer_id, g_renderer_len);
  shim_read_set_text(list, 1, entry->context_id, entry->context_len);
  shim_read_set_text(list, 2, (const unsigned short*)type->str, (int)type->length);
  shim_read_set_text(list, 3, body != NULL ? (const unsigned short*)body->str : NULL,
                     body != NULL ? (int)body->length : 0);
  list->base.release(&list->base);
  list = NULL;
  frame->send_process_message(frame, PID_BROWSER, message);
  message = NULL;
  sent = 1;
done:
  if (!sent) {
    if (entry != NULL && frame == NULL) frame = current->get_frame(current);
    if (entry != NULL && entry->refused < 8) {
      entry->refused++;
      shim_webmcp_notify(frame, entry->context_id, entry->context_len,
          WEBMCP_NATIVE_REFUSED, cause,
          type != NULL ? (const unsigned short*)type->str : NULL,
          type != NULL ? (int)type->length : 0);
    }
    if (exception != NULL)
      shim_set_str(exception, SHIM_UTF16_LITERAL("Gormlin WebMCP channel refused the message"),
                  shim_utf16_length(SHIM_UTF16_LITERAL("Gormlin WebMCP channel refused the message")));
  }
  if (list != NULL) list->base.release(&list->base);
  if (message != NULL) message->base.release(&message->base);
  wm_free_user(type);
  wm_free_user(body);
  if (object != NULL) object->base.release(&object->base);
  if (values != NULL) {
    size_t i;
    for (i = 0; i < count; i++)
      if (values[i] != NULL) values[i]->base.release(&values[i]->base);
  }
  if (frame != NULL) frame->base.release(&frame->base);
  if (current != NULL) current->base.release(&current->base);
  return 1;
}

cef_v8handler_t* shim_webmcp_post_handler(void) {
  cef_v8handler_t* handler = (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  if (handler != NULL) handler->execute = wm_post_execute;
  return handler;
}

void shim_webmcp_render_released(cef_browser_t* browser, cef_v8context_t* context) {
  shim_page_canvas_render_context_released(context);
  int i, bid = render_browser_id(browser);
  shim_branding_context_released(browser, context);
  for (i = 0; i < WEBMCP_CONTEXT_SLOTS; i++) {
    wm_context_t* entry = &g_wm_contexts[i];
    if (!entry->used || entry->browser_id != bid ||
        !wm_same_context(context, entry->context)) continue;
    if (entry->deliver != NULL) entry->deliver->base.release(&entry->deliver->base);
    entry->context->base.release(&entry->context->base);
    memset(entry, 0, sizeof(*entry));
    return;
  }
}

wm_browser_t* shim_webmcp_browser_entry(int browser_id, int* overflowed) {
  *overflowed = g_wm_browser_overflow;
  return wm_find_browser(browser_id);
}
