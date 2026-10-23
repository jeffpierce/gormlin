//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_shell_menu.h"

static void wide(cef_string_t* out, const unsigned short* text) {
  shim_set_str(out, text, shim_utf16_length(text));
}

static int shell_frame(cef_frame_t* frame) {
  return frame != NULL && frame->is_main != NULL && frame->is_main(frame);
}

static int CEF_CALLBACK menu_surface_execute(cef_v8handler_t* self,
    const cef_string_t* name, cef_v8value_t* object, size_t count,
    cef_v8value_t* const* values, cef_v8value_t** result,
    cef_string_t* exception) {
  cef_v8context_t *current = NULL, *actual = NULL;
  cef_v8value_t* labels_value = NULL;
  cef_browser_t* browser = NULL;
  cef_frame_t* frame = NULL;
  cef_process_message_t* message = NULL;
  cef_list_value_t* args = NULL;
  read_context_slot_t* slot = NULL;
  unsigned short frame_id[READ_FRAME_CAP];
  int frame_len = 0, token, label_count, i, sent = 0;
  (void)self; (void)name;
  if (result != NULL) *result = p_cef_v8value_create_undefined();
  if (count != 2 || values == NULL || values[0] == NULL || values[1] == NULL ||
      values[0]->is_int == NULL || !values[0]->is_int(values[0]) ||
      values[0]->get_int_value == NULL || values[1]->is_array == NULL ||
      !values[1]->is_array(values[1]) || values[1]->get_array_length == NULL)
    goto done;
  token = values[0]->get_int_value(values[0]);
  label_count = values[1]->get_array_length(values[1]);
  if (token <= 0 || label_count < 0 || label_count > SHIM_SHELL_MENU_MAX_ITEMS ||
      values[1]->get_value_byindex == NULL) goto done;
  current = p_cef_v8context_get_current_context();
  if (current == NULL) goto done;
  frame = current->get_frame(current);
  browser = current->get_browser(current);
  if (!shell_frame(frame) || !render_get_actual(browser, frame, &actual,
      &slot, frame_id, &frame_len) || slot == NULL) goto done;
  if (frame->send_process_message == NULL) goto done;
  current->base.add_ref(&current->base);
  if (actual->is_same == NULL || !actual->is_same(actual, current)) goto done;
  message = shim_read_message("gormlin.shell.menu_surface.v1", (size_t)(4 + label_count));
  if (message == NULL || message->get_argument_list == NULL) goto done;
  args = message->get_argument_list(message);
  if (args == NULL || !shim_read_set_text(args, 0, g_renderer_id, g_renderer_len) ||
      !shim_read_set_text(args, 1, slot->context_id, slot->context_len) ||
      !args->set_int(args, 2, token) || !args->set_int(args, 3, label_count)) goto done;
  for (i = 0; i < label_count; i++) {
    cef_string_userfree_t text;
    labels_value = values[1]->get_value_byindex(values[1], i);
    if (labels_value == NULL || labels_value->is_string == NULL ||
        !labels_value->is_string(labels_value) || labels_value->get_string_value == NULL)
      goto done;
    text = labels_value->get_string_value(labels_value);
    if (text == NULL || text->length > SHIM_SHELL_MENU_LABEL_UNITS ||
        !shim_read_set_text(args, (size_t)(4 + i),
            (const unsigned short*)text->str, (int)text->length)) {
      if (text != NULL) p_cef_string_userfree_utf16_free((void*)text);
      goto done;
    }
    p_cef_string_userfree_utf16_free((void*)text);
    labels_value->base.release(&labels_value->base);
    labels_value = NULL;
  }
  args->base.release(&args->base);
  args = NULL;
  frame->send_process_message(frame, PID_BROWSER, message);
  message = NULL;
  sent = 1;
done:
  if (!sent && exception != NULL)
    wide(exception, SHIM_UTF16_LITERAL("Gormlin menu surface was not accepted by the native channel"));
  if (args != NULL) args->base.release(&args->base);
  if (message != NULL) message->base.release(&message->base);
  if (labels_value != NULL) labels_value->base.release(&labels_value->base);
  if (object != NULL) object->base.release(&object->base);
  if (values != NULL) {
    size_t j;
    for (j = 0; j < count; j++)
      if (values[j] != NULL) values[j]->base.release(&values[j]->base);
  }
  if (browser != NULL) browser->base.release(&browser->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (actual != NULL) actual->base.release(&actual->base);
  if (current != NULL) current->base.release(&current->base);
  return 1;
}

int shim_shell_menu_render_install(cef_browser_t* browser, cef_frame_t* frame,
    cef_v8context_t* context, cef_v8value_t* global) {
  cef_v8handler_t* handler;
  cef_v8value_t* function;
  cef_string_t key;
  int installed = 0;
  if (!shell_frame(frame) || context == NULL || global == NULL) return 0;
  handler = (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  if (handler == NULL) return 0;
  handler->execute = menu_surface_execute;
  wide(&key, SHIM_UTF16_LITERAL("__gormlinNativeMenuSurface"));
  handler->base.add_ref(&handler->base);
  function = p_cef_v8value_create_function(&key, handler);
  handler->base.release(&handler->base);
  if (function != NULL) {
    function->base.add_ref(&function->base);
    installed = global->set_value_bykey(global, &key, function,
        V8_PROPERTY_ATTRIBUTE_NONE);
    function->base.release(&function->base);
  }
  (void)browser;
  return installed;
}
