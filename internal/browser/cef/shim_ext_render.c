//go:build windows || darwin || linux

/* Live browser extensions in the renderer: runs the script Go sends in the
 * hidden chrome://extensions page's main world, where chrome.developerPrivate
 * and chrome.management exist. The script reports through __gormlinExtDone,
 * installed here just before it runs. A script that throws before it can
 * report is reported here with the exception's message. */

#include "shim_internal.h"

static void ext_wide(cef_string_t* out, const unsigned short* literal) {
  shim_set_str(out, literal, shim_utf16_length(literal));
}

static void ext_send(cef_frame_t* frame, const unsigned short* id, int id_len,
                     int ok, const unsigned short* payload, int payload_len) {
  cef_process_message_t* message = shim_read_message("gormlin.ext.result.v1", 3);
  cef_list_value_t* list = message != NULL && message->get_argument_list != NULL
                               ? message->get_argument_list(message) : NULL;
  if (list == NULL) {
    if (message != NULL) message->base.release(&message->base);
    return;
  }
  shim_read_set_text(list, 0, id, id_len);
  list->set_int(list, 1, ok ? 1 : 0);
  shim_read_set_text(list, 2, payload, payload_len);
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
}

static void ext_send_text(cef_frame_t* frame, const unsigned short* id,
                          int id_len, int ok, const unsigned short* text) {
  ext_send(frame, id, id_len, ok, text, shim_utf16_length(text));
}

/* __gormlinExtDone(call_id, ok, payload) */
static int CEF_CALLBACK ext_done_execute(cef_v8handler_t* self,
    const cef_string_t* name, cef_v8value_t* object, size_t count,
    cef_v8value_t* const* values, cef_v8value_t** result,
    cef_string_t* exception) {
  cef_v8context_t* current = p_cef_v8context_get_current_context();
  cef_frame_t* frame = current != NULL ? current->get_frame(current) : NULL;
  cef_string_userfree_t id = NULL, payload = NULL;
  int sent = 0, ok = 0;
  (void)self; (void)name;
  if (result != NULL) *result = p_cef_v8value_create_undefined();
  if (count == 3 && values != NULL && frame != NULL && frame->is_main(frame) &&
      values[0]->is_string(values[0]) && values[1]->is_int(values[1]) &&
      values[2]->is_string(values[2])) {
    id = values[0]->get_string_value(values[0]);
    payload = values[2]->get_string_value(values[2]);
    ok = values[1]->get_int_value(values[1]);
    if (id != NULL && id->length > 0 && id->length <= EXT_CALL_CAP &&
        (payload == NULL || payload->length <= EXT_RESULT_CAP)) {
      ext_send(frame, (const unsigned short*)id->str, (int)id->length, ok,
               payload != NULL ? (const unsigned short*)payload->str : NULL,
               payload != NULL ? (int)payload->length : 0);
      sent = 1;
    } else if (id != NULL && id->length > 0 && id->length <= EXT_CALL_CAP) {
      ext_send_text(frame, (const unsigned short*)id->str, (int)id->length, 0,
          SHIM_UTF16_LITERAL("Chrome's answer is larger than Gormlin will read (1 MiB)"));
      sent = 1;
    }
  }
  if (!sent && exception != NULL)
    ext_wide(exception, SHIM_UTF16_LITERAL("Gormlin extension result was not accepted by the native channel"));
  if (id != NULL) p_cef_string_userfree_utf16_free((void*)id);
  if (payload != NULL) p_cef_string_userfree_utf16_free((void*)payload);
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

/* Installs the reporter on the context's global. Returns 1 on success. */
static int ext_install(cef_v8context_t* context) {
  cef_v8value_t *global, *fn;
  cef_v8handler_t* handler = (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  cef_string_t key;
  int ok = 0;
  if (handler == NULL) return 0;
  handler->execute = ext_done_execute;
  ext_wide(&key, SHIM_UTF16_LITERAL("__gormlinExtDone"));
  global = context->get_global(context);
  handler->base.add_ref(&handler->base); /* create_function consumes one */
  fn = p_cef_v8value_create_function(&key, handler);
  handler->base.release(&handler->base);
  if (global != NULL && fn != NULL) {
    fn->base.add_ref(&fn->base); /* set_value_bykey consumes one */
    ok = global->set_value_bykey(global, &key, fn, V8_PROPERTY_ATTRIBUTE_NONE);
  }
  if (fn != NULL) fn->base.release(&fn->base);
  if (global != NULL) global->base.release(&global->base);
  return ok;
}

int shim_ext_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* list;
  cef_v8context_t* context;
  cef_v8value_t* value = NULL;
  cef_v8exception_t* error = NULL;
  unsigned short *id = NULL, *script = NULL;
  int id_len = 0, script_len = 0, evaluated = 0;
  cef_string_t code, empty;
  (void)browser;
  if (!shim_read_name_is(message, "gormlin.ext.run.v1")) return 0;
  if (source != PID_BROWSER || frame == NULL || !frame->is_main(frame) ||
      message->get_argument_list == NULL) return 1;
  list = message->get_argument_list(message);
  if (list == NULL) return 1;
  if (!shim_frame_url_has_prefix(frame, EXT_URL_PREFIX)) {
    /* The control page is no longer chrome://extensions: run nothing. */
    if (shim_read_arg_text(list, 0, EXT_CALL_CAP, &id, &id_len) == 0)
      ext_send_text(frame, id, id_len, 0,
          SHIM_UTF16_LITERAL("control page is not chrome://extensions"));
    list->base.release(&list->base);
    free(id);
    return 1;
  }
  if (list->get_size(list) != 2 ||
      shim_read_arg_text(list, 0, EXT_CALL_CAP, &id, &id_len) != 0 ||
      shim_read_arg_text(list, 1, EXT_SCRIPT_CAP, &script, &script_len) != 0) {
    list->base.release(&list->base);
    free(id);
    return 1;
  }
  list->base.release(&list->base);
  context = frame->get_v8_context != NULL ? frame->get_v8_context(frame) : NULL;
  if (context == NULL || !context->is_valid(context) || !context->enter(context)) {
    ext_send_text(frame, id, id_len, 0,
        SHIM_UTF16_LITERAL("The Chrome extensions page has no script context"));
  } else {
    if (!ext_install(context)) {
      ext_send_text(frame, id, id_len, 0,
          SHIM_UTF16_LITERAL("The extensions page refused Gormlin's result function"));
    } else {
      shim_set_str(&code, script, script_len);
      memset(&empty, 0, sizeof(empty));
      evaluated = context->eval(context, &code, &empty, 1, &value, &error);
      if (!evaluated) {
        cef_string_userfree_t text = error != NULL ? error->get_message(error) : NULL;
        ext_send(frame, id, id_len, 0,
                 text != NULL ? (const unsigned short*)text->str : NULL,
                 text != NULL ? (int)text->length : 0);
        if (text != NULL) p_cef_string_userfree_utf16_free((void*)text);
      }
    }
    context->exit(context);
  }
  if (value != NULL) value->base.release(&value->base);
  if (error != NULL) error->base.release(&error->base);
  if (context != NULL) context->base.release(&context->base);
  free(id);
  free(script);
  return 1;
}
