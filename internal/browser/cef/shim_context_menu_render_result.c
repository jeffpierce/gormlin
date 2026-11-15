//go:build windows || darwin || linux

#include "shim_internal.h"

#define RESULT_ID_CAP 128
#define RESULT_CAUSE_CAP 64

static int v8_string(cef_v8value_t* value, unsigned short* out, int capacity,
                     int* length, int allow_empty) {
  cef_string_userfree_t text;
  if (value == NULL || value->is_string == NULL || !value->is_string(value))
    return 0;
  text = value->get_string_value(value);
  if (text == NULL || (!allow_empty && text->length == 0) ||
      text->length >= (size_t)capacity) {
    if (text != NULL) p_cef_string_userfree_utf16_free((void*)text);
    return 0;
  }
  if (text->length > 0)
    memcpy(out, text->str, text->length * sizeof(unsigned short));
  *length = (int)text->length;
  p_cef_string_userfree_utf16_free((void*)text);
  return 1;
}

static int v8_integer(cef_v8value_t* value, int* out) {
  if (value == NULL || value->is_int == NULL || !value->is_int(value) ||
      value->get_int_value == NULL) return 0;
  *out = value->get_int_value(value);
  return 1;
}

static int text_is(const unsigned short* value, int length,
                   const unsigned short* expected, int expected_len) {
  return value != NULL && length == expected_len &&
      memcmp(value, expected, (size_t)length * sizeof(unsigned short)) == 0;
}

static int cause_is_allowed(const unsigned short* cause, int length) {
  static const unsigned short *const values[] = {
    SHIM_UTF16_LITERAL("NotAllowedError"), SHIM_UTF16_LITERAL("SecurityError"),
    SHIM_UTF16_LITERAL("DataError"), SHIM_UTF16_LITERAL("TypeError"),
    SHIM_UTF16_LITERAL("InvalidStateError"), SHIM_UTF16_LITERAL("AbortError"),
    SHIM_UTF16_LITERAL("TimeoutError"), SHIM_UTF16_LITERAL("UnknownError"),
    SHIM_UTF16_LITERAL("ClipboardError"),
    SHIM_UTF16_LITERAL("clipboard_api_unavailable"),
    SHIM_UTF16_LITERAL("renderer_context_unavailable"),
    SHIM_UTF16_LITERAL("effect_script_unavailable"),
    SHIM_UTF16_LITERAL("report_callback_unavailable"),
    SHIM_UTF16_LITERAL("effect_argument_unavailable"),
    SHIM_UTF16_LITERAL("effect_execution_failed"),
    SHIM_UTF16_LITERAL("download_image_no_result"),
    SHIM_UTF16_LITERAL("png_encoding_unavailable"),
    SHIM_UTF16_LITERAL("png_exceeds_16mib"),
    SHIM_UTF16_LITERAL("renderer_message_refused"),
    SHIM_UTF16_LITERAL("clipboard_write_failed")
  };
  size_t i;
  for (i = 0; i < sizeof(values) / sizeof(values[0]); i++)
    if (text_is(cause, length, values[i], shim_utf16_length(values[i]))) return 1;
  return length == 0;
}

static int send_clipboard_result(cef_frame_t* frame,
    const unsigned short* operation, int operation_len, int action,
    const unsigned short* outcome, int outcome_len,
    const unsigned short* cause, int cause_len, int png_bytes,
    int width, int height) {
  cef_process_message_t* message =
      shim_read_message("gormlin.contextmenu.clipboard.result.v1", 7);
  cef_list_value_t* args = NULL;
  int sent = 0;
  if (message == NULL) goto done;
  if (frame == NULL || frame->send_process_message == NULL ||
      message->get_argument_list == NULL) goto done;
  args = message->get_argument_list(message);
  if (args != NULL && shim_read_set_text(args, 0, operation, operation_len) &&
      args->set_int(args, 1, action) &&
      shim_read_set_text(args, 2, outcome, outcome_len) &&
      shim_read_set_text(args, 3, cause, cause_len) &&
      args->set_int(args, 4, png_bytes) && args->set_int(args, 5, width) &&
      args->set_int(args, 6, height)) {
    args->base.release(&args->base);
    args = NULL;
    frame->send_process_message(frame, PID_BROWSER, message);
    sent = 1;
    message = NULL;
  }
done:
  if (args != NULL) args->base.release(&args->base);
  if (message != NULL) message->base.release(&message->base);
  return sent;
}

void shim_context_menu_report_setup_failure(cef_frame_t* frame,
    const unsigned short* operation, int operation_len, int action,
    const unsigned short* cause) {
  const unsigned short* failed = SHIM_UTF16_LITERAL("failed");
  send_clipboard_result(frame, operation, operation_len, action, failed, 6,
      cause, shim_utf16_length(cause), 0, 0, 0);
}

static int CEF_CALLBACK clipboard_result_execute(cef_v8handler_t* self,
    const cef_string_t* name, cef_v8value_t* object, size_t count,
    cef_v8value_t* const* values, cef_v8value_t** result,
    cef_string_t* exception) {
  cef_v8context_t* current = NULL;
  cef_browser_t* browser = NULL;
  cef_frame_t* frame = NULL;
  unsigned short operation[RESULT_ID_CAP], action_text[16];
  unsigned short outcome[32], cause[RESULT_CAUSE_CAP];
  int operation_len = 0, action_len = 0, outcome_len = 0, cause_len = 0;
  int action, png_bytes, width, height, sent = 0;
  const unsigned short* copy_image = SHIM_UTF16_LITERAL("copy_image");
  const unsigned short* copy_text = SHIM_UTF16_LITERAL("copy_text");
  const unsigned short* ok = SHIM_UTF16_LITERAL("ok");
  const unsigned short* failed = SHIM_UTF16_LITERAL("failed");
  const unsigned short* unavailable = SHIM_UTF16_LITERAL("image_unavailable");
  const unsigned short* too_large = SHIM_UTF16_LITERAL("image_too_large");
  (void)self; (void)name; (void)exception;
  if (result != NULL) *result = p_cef_v8value_create_undefined();
  if (count != 7 || values == NULL ||
      !v8_string(values[0], operation, RESULT_ID_CAP, &operation_len, 0) ||
      !v8_string(values[1], action_text, 16, &action_len, 0) ||
      !v8_string(values[2], outcome, 32, &outcome_len, 0) ||
      !v8_string(values[3], cause, RESULT_CAUSE_CAP, &cause_len, 1) ||
      !v8_integer(values[4], &png_bytes) ||
      !v8_integer(values[5], &width) || !v8_integer(values[6], &height))
    goto done;
  if (text_is(action_text, action_len, copy_image, 10))
    action = SHIM_CONTEXT_CLIPBOARD_IMAGE;
  else if (text_is(action_text, action_len, copy_text, 9))
    action = SHIM_CONTEXT_CLIPBOARD_TEXT;
  else goto done;
  if (!text_is(outcome, outcome_len, ok, 2) &&
      !text_is(outcome, outcome_len, failed, 6) &&
      !text_is(outcome, outcome_len, unavailable, 16) &&
      !text_is(outcome, outcome_len, too_large, 15)) goto done;
  if (action == SHIM_CONTEXT_CLIPBOARD_TEXT &&
      !text_is(outcome, outcome_len, ok, 2) &&
      !text_is(outcome, outcome_len, failed, 6)) goto done;
  if (!cause_is_allowed(cause, cause_len) || png_bytes < 0 ||
      png_bytes > 16 * 1024 * 1024 || width < 0 || height < 0) goto done;
  current = p_cef_v8context_get_current_context();
  if (current == NULL) goto done;
  frame = current->get_frame(current);
  browser = current->get_browser(current);
  if (frame == NULL || browser == NULL) goto done;
  sent = send_clipboard_result(frame, operation, operation_len, action,
      outcome, outcome_len, cause, cause_len, png_bytes, width, height);
done:
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
  if (current != NULL) current->base.release(&current->base);
  if (object != NULL) object->base.release(&object->base);
  if (values != NULL) {
    size_t i;
    for (i = 0; i < count; i++)
      if (values[i] != NULL) values[i]->base.release(&values[i]->base);
  }
  (void)sent;
  return 1;
}

cef_v8value_t* shim_context_menu_create_report_function(void) {
  cef_v8handler_t* handler =
      (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  cef_v8value_t* report;
  cef_string_t name;
  if (handler == NULL) return NULL;
  handler->execute = clipboard_result_execute;
  shim_set_str(&name, SHIM_UTF16_LITERAL("report"), 6);
  handler->base.add_ref(&handler->base);
  report = p_cef_v8value_create_function(&name, handler);
  handler->base.release(&handler->base);
  return report;
}
