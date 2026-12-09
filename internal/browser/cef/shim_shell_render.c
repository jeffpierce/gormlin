//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_shell_menu.h"
#include "shim_page_canvas_bridge.h"

#include <wchar.h>

static void wide(cef_string_t* out, const unsigned short* literal) {
  shim_set_str(out, literal, shim_utf16_length(literal));
}

static int shell_frame(cef_frame_t* frame) {
  return frame != NULL && frame->is_main != NULL && frame->is_main(frame);
}

static int CEF_CALLBACK shell_post_execute(cef_v8handler_t* self,
    const cef_string_t* name, cef_v8value_t* object, size_t count,
    cef_v8value_t* const* values, cef_v8value_t** result,
    cef_string_t* exception) {
  cef_v8context_t* current = NULL;
  cef_v8context_t* actual = NULL;
  cef_frame_t* frame = NULL;
  cef_browser_t* browser = NULL;
  read_context_slot_t* slot = NULL;
  unsigned short frame_id[READ_FRAME_CAP];
  int frame_len = 0;
  cef_string_userfree_t body = NULL;
  cef_process_message_t* message = NULL;
  int sent = 0;
  (void)self; (void)name;
  if (result != NULL) *result = p_cef_v8value_create_undefined();
  if (count != 1 || values == NULL || values[0] == NULL ||
      !values[0]->is_string(values[0])) goto done;
  body = values[0]->get_string_value(values[0]);
  if (body == NULL || body->length > SHELL_MAX_UNITS) goto done;
  current = p_cef_v8context_get_current_context();
  if (current == NULL) goto done;
  frame = current->get_frame(current);
  browser = current->get_browser(current);
  if (!shell_frame(frame) || !render_get_actual(browser, frame, &actual,
      &slot, frame_id, &frame_len) || slot == NULL) goto done;
  current->base.add_ref(&current->base);
  if (!actual->is_same(actual, current)) goto done;
  message = shim_shell_wire_build("gormlin.shell.in.shared.v1",
      g_renderer_id, g_renderer_len, slot->context_id, slot->context_len,
      (const unsigned short*)body->str, (int)body->length);
  if (message == NULL) goto done;
  frame->send_process_message(frame, PID_BROWSER, message);
  message = NULL;
  sent = 1;
done:
  if (!sent && exception != NULL)
    wide(exception, SHIM_UTF16_LITERAL("Gormlin shell message was not accepted by the native channel"));
  if (message != NULL) message->base.release(&message->base);
  if (body != NULL) p_cef_string_userfree_utf16_free((void*)body);
  if (object != NULL) object->base.release(&object->base);
  if (values != NULL) {
    size_t i;
    for (i = 0; i < count; i++)
      if (values[i] != NULL) values[i]->base.release(&values[i]->base);
  }
  if (browser != NULL) browser->base.release(&browser->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (actual != NULL) actual->base.release(&actual->base);
  if (current != NULL) current->base.release(&current->base);
  return 1;
}

void shim_shell_render_created(cef_browser_t* browser, cef_frame_t* frame,
                               cef_v8context_t* context) {
  shim_page_canvas_render_context_created(browser, frame, context);
  cef_v8handler_t* handler;
  cef_v8value_t *global = NULL, *native_post = NULL, *value = NULL;
  cef_v8exception_t* error = NULL;
  cef_process_message_t* message = NULL;
  cef_list_value_t* args = NULL;
  cef_string_t key, code, script;
  read_context_slot_t* slot = NULL;
  cef_v8context_t* actual = NULL;
  unsigned short frame_id[READ_FRAME_CAP];
  int frame_len = 0, injected = 0;
  /* Activation can post Ready before the page transport attaches. Replace the
   * temporary listener before replaying so live delivery needs no extra work.
   * Bound early parsing in UTF-16 units without narrowing the byte budget of
   * the browser-side deferred state buffer. */
  static const unsigned short* bootstrap = SHIM_UTF16_LITERAL(
      "(() => {\n"
      "  let pendingReady;\n"
      "  const listeners = [retainReady];\n"
      "  const send = window.__gormlinNativePost;\n"
      "  delete window.__gormlinNativePost;\n"
      "\n"
      "  function retainReady({data}) {\n"
      "    if (typeof data !== 'string' || data.length > 8 * 1024 * 1024) return;\n"
      "    let envelope;\n"
      "    try { envelope = JSON.parse(data); } catch { return; }\n"
      "    const bridge = envelope?.payload;\n"
      "    const ready = bridge?.payload;\n"
      "    if (envelope?.kind === 'event' && bridge?.schema_version === 'gormlin.host.ready.v1'\n"
      "        && typeof bridge.correlation_id === 'string' && bridge.correlation_id.length > 0\n"
      "        && ready && typeof ready === 'object' && !Array.isArray(ready)) pendingReady = data;\n"
      "  }\n"
      "\n"
      "  function deliver(data) {\n"
      "    const event = {data};\n"
      "    for (const fn of listeners.slice()) try { fn(event); } catch (e) { console.error(e); }\n"
      "  }\n"
      "\n"
      "  const channel = Object.freeze({\n"
      "    postMessage: send,\n"
      "    addEventListener: (type, fn) => {\n"
      "      if (type !== 'message' || typeof fn !== 'function' || listeners.length >= 128) return;\n"
      "      if (listeners[0] !== retainReady) { listeners.push(fn); return; }\n"
      "      listeners[0] = fn;\n"
      "      const ready = pendingReady;\n"
      "      pendingReady = undefined;\n"
      "      if (ready !== undefined) deliver(ready);\n"
      "    }\n"
      "  });\n"
      "  Object.defineProperty(window, 'gormlinHost', {value: channel});\n"
      "  Object.defineProperty(window, '__gormlinDeliver', {value: deliver});\n"
      "})();\n");
  /* Only the shell browser (extra_info kind) gets window.gormlinHost; page
   * frames never see the shell bootstrap. */
  if (shim_webmcp_browser_kind(browser) != WEBMCP_KIND_SHELL) goto done;
  if (!shell_frame(frame) || context == NULL ||
      !shim_frame_url_has_prefix(frame, SHELL_URL_PREFIX) ||
      !render_get_actual(browser, frame, &actual, &slot, frame_id,
                         &frame_len) || slot == NULL) goto done;
  if (!context->enter(context)) goto done;
  global = context->get_global(context);
  handler = (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  if (global == NULL || handler == NULL) {
    if (handler != NULL) handler->base.release(&handler->base);
    context->exit(context);
    goto done;
  }
  handler->execute = shell_post_execute;
  wide(&key, SHIM_UTF16_LITERAL("__gormlinNativePost"));
  handler->base.add_ref(&handler->base); /* create_function consumes one */
  native_post = p_cef_v8value_create_function(&key, handler);
  handler->base.release(&handler->base);
  if (native_post != NULL) {
    native_post->base.add_ref(&native_post->base);
    injected = global->set_value_bykey(global, &key, native_post,
                                        V8_PROPERTY_ATTRIBUTE_NONE);
  }
  /* The menu-surface function is an extra: if it fails to install, the
   * shell channel must still come up. The frontend reports a missing
   * __gormlinNativeMenuSurface as shell.context_menu.surface.post. */
  if (injected)
    (void)shim_shell_menu_render_install(browser, frame, context, global);
  wide(&code, bootstrap);
  wide(&script, SHIM_UTF16_LITERAL("gormlin://shell/channel-bootstrap.js"));
  if (injected) injected = context->eval(context, &code, &script, 1,
                                         &value, &error);
  context->exit(context);
  if (value != NULL) value->base.release(&value->base);
  if (error != NULL) error->base.release(&error->base);
  if (native_post != NULL) native_post->base.release(&native_post->base);
  global->base.release(&global->base);
  if (!injected) goto done;
  message = shim_read_message("gormlin.shell.context.v1", 2);
  if (message == NULL) goto done;
  args = message->get_argument_list(message);
  if (args == NULL || !shim_read_set_text(args, 0, g_renderer_id, g_renderer_len) ||
      !shim_read_set_text(args, 1, slot->context_id, slot->context_len)) goto done;
  args->base.release(&args->base); args = NULL;
  frame->send_process_message(frame, PID_BROWSER, message);
  message = NULL;
done:
  if (args != NULL) args->base.release(&args->base);
  if (message != NULL) message->base.release(&message->base);
  if (actual != NULL) actual->base.release(&actual->base);
}

int shim_shell_render_message(cef_browser_t* browser, cef_frame_t* frame,
                              cef_process_id_t source,
                              cef_process_message_t* message) {
  shell_wire_view_t wire;
  int frame_len = 0, accepted = 0;
  unsigned short frame_id[READ_FRAME_CAP];
  read_context_slot_t* slot = NULL;
  cef_v8context_t* current = NULL;
  cef_v8value_t *global = NULL, *deliver = NULL, *data = NULL, *result = NULL;
  cef_string_t key, text;
  memset(&wire, 0, sizeof(wire));
  if (!shim_read_name_is(message, "gormlin.shell.out.shared.v1")) return 0;
  if (source != PID_BROWSER || !shell_frame(frame) ||
      !render_get_actual(browser, frame, &current, &slot, frame_id,
                         &frame_len) || slot == NULL) goto done;
  if (!shim_shell_wire_read(message, &wire)) goto done;
  if (wire.renderer_len != g_renderer_len ||
      wire.context_len != slot->context_len ||
      memcmp(wire.renderer, g_renderer_id,
             (size_t)wire.renderer_len * sizeof(unsigned short)) != 0 ||
      memcmp(wire.context, slot->context_id,
             (size_t)wire.context_len * sizeof(unsigned short)) != 0)
    goto done;
  if (!current->enter(current)) goto done;
  global = current->get_global(current);
  wide(&key, SHIM_UTF16_LITERAL("__gormlinDeliver"));
  if (global != NULL) deliver = global->get_value_bykey(global, &key);
  shim_set_str(&text, wire.body, wire.body_len);
  if (deliver != NULL && deliver->is_function(deliver))
    data = p_cef_v8value_create_string(&text);
  if (data != NULL) {
    cef_v8value_t* values[1] = {data};
    data->base.add_ref(&data->base);
    current->base.add_ref(&current->base);
    result = deliver->execute_function_with_context(deliver, current,
                                                     NULL, 1, values);
    accepted = result != NULL;
  }
  current->exit(current);
done:
  if (result != NULL) result->base.release(&result->base);
  if (data != NULL) data->base.release(&data->base);
  if (deliver != NULL) deliver->base.release(&deliver->base);
  if (global != NULL) global->base.release(&global->base);
  if (current != NULL) current->base.release(&current->base);
  shim_shell_wire_release(&wire);
  (void)accepted;
  return 1;
}
