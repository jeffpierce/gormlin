//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"

#include <stdio.h>

#define READ_NAME_CAP 64

static void read_free_user_string(cef_string_userfree_t value) {
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
}

int render_frame_id(cef_frame_t* frame, unsigned short* out) {
  if (frame == NULL || frame->get_identifier == NULL) return 0;
  cef_string_userfree_t value = frame->get_identifier(frame);
  if (value == NULL) return 0;
  int n = value->length > READ_FRAME_CAP ? -1 : (int)value->length;
  if (n > 0) memcpy(out, value->str, (size_t)n * sizeof(unsigned short));
  read_free_user_string(value);
  return n;
}

int shim_read_name_is(cef_process_message_t* message, const char* name) {
  cef_string_userfree_t actual;
  size_t i, n;
  if (message == NULL || name == NULL || message->get_name == NULL) return 0;
  actual = message->get_name(message);
  if (actual == NULL) return 0;
  n = strlen(name);
  if (actual->length != n) {
    read_free_user_string(actual);
    return 0;
  }
  for (i = 0; i < n; i++) {
    if (((const unsigned short*)actual->str)[i] != (unsigned short)name[i]) {
      read_free_user_string(actual);
      return 0;
    }
  }
  read_free_user_string(actual);
  return 1;
}

int shim_read_arg_text(cef_list_value_t* list, size_t index, int cap,
                       unsigned short** out, int* length) {
  cef_string_userfree_t value;
  unsigned short* copy;
  size_t n;
  if (out == NULL || length == NULL || list == NULL || cap < 0 ||
      list->get_type(list, index) != VTYPE_STRING ||
      list->get_string == NULL) return -1;
  value = list->get_string(list, index);
  /* CefString::DetachToUserFree returns NULL for a valid empty string.
   * VTYPE_STRING above is the type check; NULL here is not malformed IPC. */
  n = value != NULL ? value->length : 0;
  if (n > (size_t)cap) {
    read_free_user_string(value);
    return -2;
  }
  copy = (unsigned short*)calloc(n + 1, sizeof(unsigned short));
  if (copy == NULL) {
    read_free_user_string(value);
    return -3;
  }
  if (n != 0) memcpy(copy, value->str, n * sizeof(unsigned short));
  read_free_user_string(value);
  *out = copy;
  *length = (int)n;
  return 0;
}

int shim_read_arg_int(cef_list_value_t* list, size_t index, int* out) {
  if (out == NULL || list == NULL || list->get_type(list, index) != VTYPE_INT ||
      list->get_int == NULL) return 0;
  *out = list->get_int(list, index);
  return 1;
}

cef_process_message_t* shim_read_message(const char* name, size_t argc) {
  unsigned short wide_name[READ_NAME_CAP];
  cef_string_t cef_name;
  cef_process_message_t* message;
  cef_list_value_t* list;
  size_t i, n;
  if (name == NULL) return NULL;
  n = strlen(name);
  if (n >= READ_NAME_CAP || p_cef_process_message_create == NULL) return NULL;
  for (i = 0; i < n; i++) wide_name[i] = (unsigned short)name[i];
  shim_set_str(&cef_name, wide_name, (int)n);
  message = p_cef_process_message_create(&cef_name);
  if (message == NULL || message->get_argument_list == NULL) return message;
  list = message->get_argument_list(message);
  if (list == NULL || list->set_size == NULL || !list->set_size(list, argc)) {
    if (list != NULL) list->base.release(&list->base);
    message->base.release(&message->base);
    return NULL;
  }
  list->base.release(&list->base);
  return message;
}

int shim_read_set_text(cef_list_value_t* list, size_t index,
                       const unsigned short* text, int length) {
  cef_string_t value;
  if (list == NULL || list->set_string == NULL || length < 0) return 0;
  shim_set_str(&value, text, length);
  return list->set_string(list, index, &value);
}
