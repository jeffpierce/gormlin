//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_shell_menu.h"

#include <stdio.h>

static int same_text(const unsigned short* value, int length,
                     const unsigned short* expected) {
  int expected_len = shim_utf16_length(expected);
  return value != NULL && length == expected_len &&
      memcmp(value, expected, (size_t)length * sizeof(unsigned short)) == 0;
}

static int allowed_label(const unsigned short* value, int length) {
  static const unsigned short *const labels[] = {
    SHIM_UTF16_LITERAL("Copy message"),
    SHIM_UTF16_LITERAL("Copy as Markdown"),
    SHIM_UTF16_LITERAL("Copy code block"),
    SHIM_UTF16_LITERAL("Quote in reply"),
    SHIM_UTF16_LITERAL("Send again"),
    SHIM_UTF16_LITERAL("Quote selection in reply"),
    SHIM_UTF16_LITERAL("Select message text"),
    SHIM_UTF16_LITERAL("Copy input"),
    SHIM_UTF16_LITERAL("Copy output"),
    SHIM_UTF16_LITERAL("Open in Gormlin's Browser tab")
  };
  size_t i;
  for (i = 0; i < sizeof(labels) / sizeof(labels[0]); i++)
    if (same_text(value, length, labels[i])) return 1;
  return 0;
}

/* Clipboard-writing items; choosing one arms the shell clipboard permission. */
int shim_shell_menu_label_writes_clipboard(const unsigned short* label, int length) {
  return same_text(label, length, SHIM_UTF16_LITERAL("Copy message")) ||
      same_text(label, length, SHIM_UTF16_LITERAL("Copy as Markdown")) ||
      same_text(label, length, SHIM_UTF16_LITERAL("Copy code block")) ||
      same_text(label, length, SHIM_UTF16_LITERAL("Copy input")) ||
      same_text(label, length, SHIM_UTF16_LITERAL("Copy output"));
}

void shim_shell_menu_reset(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL) return;
  slot->shell_menu_surface_valid = 0;
  slot->shell_menu_surface_token = 0;
  slot->shell_menu_surface_count = 0;
  slot->shell_menu_received_tick = 0;
  memset(slot->shell_menu_labels, 0, sizeof(slot->shell_menu_labels));
  shim_shell_menu_close(handle);
}

void shim_shell_menu_close(int handle) {
  shim_slot_t* slot = shim_slot_get(handle);
  if (slot == NULL) return;
  slot->shell_menu_open_token = 0;
  slot->shell_menu_open_count = 0;
  memset(slot->shell_menu_open_labels, 0, sizeof(slot->shell_menu_open_labels));
}

int shim_shell_menu_store(int handle, cef_list_value_t* args, int token,
                          int count, size_t labels_start) {
  shim_slot_t* slot = shim_slot_get(handle);
  unsigned short labels[SHIM_SHELL_MENU_MAX_ITEMS][SHIM_SHELL_MENU_LABEL_UNITS + 1];
  int i;
  if (slot != NULL) shim_shell_menu_reset(handle);
  if (slot == NULL || args == NULL || token <= 0 || count < 0 ||
      count > SHIM_SHELL_MENU_MAX_ITEMS || args->get_size(args) != labels_start + (size_t)count)
    return 0;
  memset(labels, 0, sizeof(labels));
  for (i = 0; i < count; i++) {
    unsigned short* value = NULL;
    int length = 0;
    if (shim_read_arg_text(args, labels_start + (size_t)i,
          SHIM_SHELL_MENU_LABEL_UNITS, &value, &length) != 0 ||
        !allowed_label(value, length)) {
      free(value);
      return 0;
    }
    memcpy(labels[i], value, (size_t)length * sizeof(unsigned short));
    free(value);
  }
  shim_shell_menu_close(handle);
  memcpy(slot->shell_menu_labels, labels, sizeof(labels));
  slot->shell_menu_surface_token = token;
  slot->shell_menu_surface_count = count;
  slot->shell_menu_received_tick = GetTickCount64();
  slot->shell_menu_surface_valid = 1;
  return 1;
}

static void append_added(shim_context_menu_policy_t* policy, int id) {
  size_t used = strlen(policy->added_ids);
  if (used < sizeof(policy->added_ids))
    snprintf(policy->added_ids + used, sizeof(policy->added_ids) - used,
        "%s%d", used == 0 ? "" : ",", id);
}

void shim_shell_menu_add(int handle, cef_menu_model_t* model, int context_kind,
                         shim_context_menu_policy_t* policy) {
  shim_slot_t* slot;
  unsigned long long now, age;
  size_t separator_index = 0;
  int i, added = 0, separator_added = 0, separator_failed = 0;
  if (policy == NULL) return;
  policy->surface_age_ms = -1;
  policy->surface_cause[0] = 0;
  if (context_kind != SHIM_CONTEXT_SHELL) return;
  slot = shim_slot_get(handle);
  shim_shell_menu_close(handle);
  if (slot == NULL || !slot->shell_menu_surface_valid) {
    snprintf(policy->surface_cause, sizeof(policy->surface_cause), "surface_missing");
    return;
  }
  now = GetTickCount64();
  age = now >= slot->shell_menu_received_tick ? now - slot->shell_menu_received_tick : 0;
  policy->surface_token = slot->shell_menu_surface_token;
  policy->surface_age_ms = age > 2147483647u ? 2147483647 : (int)age;
  if (age > 1000u) {
    snprintf(policy->surface_cause, sizeof(policy->surface_cause), "surface_stale");
    shim_shell_menu_reset(handle);
    return;
  }
  if (slot->shell_menu_surface_count == 0) {
    snprintf(policy->surface_cause, sizeof(policy->surface_cause),
        policy->has_image || policy->has_link || policy->has_selection || policy->editable
            ? "native_items_retained" : "no_items_for_surface");
  } else if (model == NULL || model->add_item == NULL) {
    snprintf(policy->surface_cause, sizeof(policy->surface_cause), "menu_model_unavailable");
  } else {
    if (model->get_count != NULL && model->get_count(model) > 0) {
      separator_index = model->get_count(model);
      if (model->add_separator != NULL) {
        separator_added = model->add_separator(model);
        separator_failed = !separator_added;
      } else {
        separator_failed = 1;
      }
    }
    for (i = 0; i < slot->shell_menu_surface_count; i++) {
      cef_string_t label;
      int length = shim_utf16_length(slot->shell_menu_labels[i]);
      shim_set_str(&label, slot->shell_menu_labels[i], length);
      if (model->add_item(model, GORM_MENU_SHELL_BASE + i, &label)) {
        append_added(policy, GORM_MENU_SHELL_BASE + i);
        memcpy(slot->shell_menu_open_labels[i], slot->shell_menu_labels[i],
            sizeof(slot->shell_menu_open_labels[i]));
        added++;
      } else break;
    }
    if (added == 0 && separator_added && model->get_count != NULL &&
        model->get_type_at != NULL && model->remove_at != NULL &&
        model->get_count(model) > separator_index &&
        model->get_type_at(model, separator_index) == MENUITEMTYPE_SEPARATOR)
      model->remove_at(model, separator_index);
    slot->shell_menu_open_token = slot->shell_menu_surface_token;
    slot->shell_menu_open_count = added;
    policy->surface_items = added;
    snprintf(policy->surface_cause, sizeof(policy->surface_cause),
        added == slot->shell_menu_surface_count && !separator_failed
            ? "surface_items_added" : "menu_item_add_failed");
  }
  slot->shell_menu_surface_valid = 0;
  slot->shell_menu_surface_token = 0;
  slot->shell_menu_surface_count = 0;
  slot->shell_menu_received_tick = 0;
  memset(slot->shell_menu_labels, 0, sizeof(slot->shell_menu_labels));
}

int shim_shell_menu_command(int handle, int command_id, int* token, int* index,
                            const unsigned short** label, int* label_len) {
  shim_slot_t* slot = shim_slot_get(handle);
  int item = command_id - GORM_MENU_SHELL_BASE;
  if (slot == NULL || item < 0 || item >= slot->shell_menu_open_count ||
      item >= SHIM_SHELL_MENU_MAX_ITEMS) return 0;
  if (token != NULL) *token = slot->shell_menu_open_token;
  if (index != NULL) *index = item;
  if (label != NULL) *label = slot->shell_menu_open_labels[item];
  if (label_len != NULL) *label_len = shim_utf16_length(slot->shell_menu_open_labels[item]);
  return 1;
}
