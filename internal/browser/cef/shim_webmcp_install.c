//go:build windows || darwin || linux

/* Installs the WebMCP polyfill in a page browser's main-frame context, before
 * any page script runs. The script evaluates to a function that C calls with
 * the native post function and that returns deliver (or undefined for an
 * insecure context). Every outcome is reported to the browser process as a
 * native.v1 receipt so the log says why a page has, or lacks, WebMCP. */

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_webmcp_render_private.h"

#define WM_SCHEME_CAP 16

static void wm_free_user(cef_string_userfree_t value) {
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
}

/* The frame's URL scheme, lower-cased, into out (WM_SCHEME_CAP units). A URL
 * with no recognisable scheme yields length 0. */
static int wm_scheme(cef_frame_t* frame, unsigned short* out) {
  cef_string_userfree_t url = frame->get_url != NULL ? frame->get_url(frame) : NULL;
  int n = 0;
  size_t i;
  if (url == NULL) return 0;
  for (i = 0; i < url->length && i < WM_SCHEME_CAP; i++) {
    unsigned short c = ((const unsigned short*)url->str)[i];
    if (c == ':') { wm_free_user(url); return n; }
    if (c >= 'A' && c <= 'Z') c = (unsigned short)(c + 32);
    if (!((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '.' || c == '-')) break;
    out[n++] = c;
  }
  wm_free_user(url);
  return 0;
}

static int wm_scheme_allowed(const unsigned short* s, int n) {
  return shim_webmcp_ascii_equals(s, n, "http") || shim_webmcp_ascii_equals(s, n, "https") ||
         shim_webmcp_ascii_equals(s, n, "file");
}

/* Result of the evaluation, as a short cause for the receipt. */
enum { WM_INSTALLED = 0, WM_INSECURE = 1, WM_EVAL_FAILED = 2, WM_CALL_FAILED = 3,
       WM_NO_FUNCTION = 4 };

static int wm_run(cef_v8context_t* context, wm_browser_t* b, cef_v8value_t** deliver,
                  unsigned short* detail, int* detail_len) {
  cef_v8value_t *script_fn = NULL, *native_post = NULL, *result = NULL;
  cef_v8exception_t* error = NULL;
  cef_v8handler_t* handler;
  cef_string_t code, url, key;
  int status = WM_EVAL_FAILED;
  *deliver = NULL;
  *detail_len = 0;
  handler = shim_webmcp_post_handler();
  if (handler == NULL) return WM_NO_FUNCTION;
  if (!context->enter(context)) {
    handler->base.release(&handler->base);
    return WM_EVAL_FAILED;
  }
  shim_set_str(&code, b->script, b->script_len);
  shim_set_str(&url, SHIM_UTF16_LITERAL("gormlin://webmcp/polyfill.js"),
               shim_utf16_length(SHIM_UTF16_LITERAL("gormlin://webmcp/polyfill.js")));
  if (!context->eval(context, &code, &url, 1, &script_fn, &error)) {
    if (error != NULL && error->get_message != NULL) {
      cef_string_userfree_t message = error->get_message(error);
      if (message != NULL) {
        int n = (int)message->length;
        if (n > 128) n = 128;
        memcpy(detail, message->str, (size_t)n * sizeof(unsigned short));
        *detail_len = n;
        wm_free_user(message);
      }
    }
    handler->base.release(&handler->base);
    goto done;
  }
  if (script_fn == NULL || !script_fn->is_function(script_fn)) {
    handler->base.release(&handler->base);
    status = WM_NO_FUNCTION;
    goto done;
  }
  shim_set_str(&key, SHIM_UTF16_LITERAL("nativePost"), 10);
  handler->base.add_ref(&handler->base); /* create_function consumes one */
  native_post = p_cef_v8value_create_function(&key, handler);
  handler->base.release(&handler->base);
  if (native_post == NULL) { status = WM_NO_FUNCTION; goto done; }
  {
    cef_v8value_t* args[1];
    args[0] = native_post;
    native_post->base.add_ref(&native_post->base); /* passed argument is consumed */
    context->base.add_ref(&context->base);         /* so is the context argument */
    result = script_fn->execute_function_with_context(script_fn, context, NULL, 1, args);
  }
  if (result == NULL) { status = WM_CALL_FAILED; goto done; }
  if (result->is_function(result)) {
    *deliver = result;
    result = NULL;
    status = WM_INSTALLED;
  } else {
    status = WM_INSECURE;
  }
done:
  context->exit(context);
  if (result != NULL) result->base.release(&result->base);
  if (native_post != NULL) native_post->base.release(&native_post->base);
  if (script_fn != NULL) script_fn->base.release(&script_fn->base);
  if (error != NULL) error->base.release(&error->base);
  return status;
}

void shim_webmcp_render_created(cef_browser_t* browser, cef_frame_t* frame,
                                cef_v8context_t* context,
                                const unsigned short* context_id, int context_len) {
  int overflowed = 0, i, status, detail_len = 0, scheme_len;
  wm_browser_t* b = shim_webmcp_browser_entry(render_browser_id(browser), &overflowed);
  unsigned short scheme[WM_SCHEME_CAP], detail[128];
  cef_v8value_t* deliver = NULL;
  wm_context_t* slot = NULL;
  if (context_len <= 0 || context_len >= WEBMCP_TOKEN_CAP) return;
  if (b == NULL) {
    if (overflowed != 0)
      shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_SKIPPED,
                         "script_table_full", NULL, 0);
    return;
  }
  if (b->kind != WEBMCP_KIND_PAGE) return;
  scheme_len = wm_scheme(frame, scheme);
  if (!wm_scheme_allowed(scheme, scheme_len)) {
    shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_SKIPPED,
                       "scheme", scheme, scheme_len);
    return;
  }
  if (b->script == NULL) {
    shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_SKIPPED,
                       "script_missing", scheme, scheme_len);
    return;
  }
  for (i = 0; i < WEBMCP_CONTEXT_SLOTS && slot == NULL; i++)
    if (!g_wm_contexts[i].used) slot = &g_wm_contexts[i];
  if (slot == NULL) {
    shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_SKIPPED,
                       "context_table_full", scheme, scheme_len);
    return;
  }
  /* The slot is claimed first: nativePost looks the context up while the
   * script runs, and the polyfill posts hello during the install call. */
  memset(slot, 0, sizeof(*slot));
  slot->used = 1;
  slot->browser_id = render_browser_id(browser);
  slot->context_len = context_len;
  memcpy(slot->context_id, context_id, (size_t)context_len * sizeof(unsigned short));
  slot->context = context;
  context->base.add_ref(&context->base);
  status = wm_run(context, b, &deliver, detail, &detail_len);
  slot->deliver = deliver;
  if (status == WM_INSTALLED) {
    shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_INSTALLED,
                       "installed", scheme, scheme_len);
    return;
  }
  if (status == WM_INSECURE) {
    shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_SKIPPED,
                       "insecure_context", scheme, scheme_len);
    return;
  }
  shim_webmcp_notify(frame, context_id, context_len, WEBMCP_NATIVE_FAILED,
      status == WM_EVAL_FAILED ? "script_error"
      : status == WM_CALL_FAILED ? "install_threw" : "script_shape",
      detail, detail_len);
}
