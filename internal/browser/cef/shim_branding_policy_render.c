//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define BRANDING_PAGE_SLOTS 128
#define BRANDING_SUFFIX_CAP 128

/* refs counts this renderer's live browser objects for the ID. CEF creates
 * the replacement browser before destroying the old one with the same ID
 * (seen on reload: the parent was branded, every child created afterwards
 * was not), so one OnBrowserDestroyed must not drop the live entry. */
typedef struct {
  int browser_id;
  int enabled;
  int refs;
  char suffix[BRANDING_SUFFIX_CAP];
} branding_page_t;

static branding_page_t g_branding_pages[BRANDING_PAGE_SLOTS];

/* Renderer receipts name only the browser. A subframe's own browser
 * connection may still be settling while its context is created; sending on
 * it from there ended the page renderer at a CEF check in about one of four
 * branding probe runs. Carry receipts on the main frame when it is local to
 * this renderer. An out-of-process frame's renderer has no local main frame
 * and keeps its own. Returns an owned reference, or NULL. */
cef_frame_t* shim_branding_receipt_frame(cef_browser_t* browser,
                                         cef_frame_t* frame) {
  cef_frame_t* main = NULL;
  if (frame != NULL && frame->is_main != NULL && frame->is_main(frame)) {
    frame->base.add_ref(&frame->base);
    return frame;
  }
  if (browser != NULL && browser->get_main_frame != NULL)
    main = browser->get_main_frame(browser);
  if (main != NULL && main->is_valid != NULL && main->is_valid(main) &&
      main->send_process_message != NULL) return main;
  if (main != NULL) main->base.release(&main->base);
  if (frame != NULL) frame->base.add_ref(&frame->base);
  return frame;
}

void shim_branding_policy_report(cef_browser_t* browser, cef_frame_t* frame,
                                const char* cause) {
  cef_process_message_t* message = NULL;
  cef_list_value_t* list;
  unsigned short wide[128];
  int i = 0, id = browser != NULL && browser->get_identifier != NULL
                       ? browser->get_identifier(browser) : -1;
  if (cause == NULL) cause = "renderer_policy_failure";
  frame = shim_branding_receipt_frame(browser, frame);
  if (browser == NULL || frame == NULL || frame->send_process_message == NULL)
    goto failed;
  while (cause[i] != 0 && i < 127) {
    wide[i] = (unsigned short)(unsigned char)cause[i];
    i++;
  }
  message = shim_read_message("gormlin.brand.policy.failure.v1", 1);
  if (message == NULL) goto failed;
  if (message->get_argument_list == NULL) goto failed;
  list = message->get_argument_list(message);
  if (list == NULL || !shim_read_set_text(list, 0, wide, i)) {
    if (list != NULL) list->base.release(&list->base);
    message->base.release(&message->base);
    message = NULL;
    goto failed;
  }
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
  frame->base.release(&frame->base);
  message = NULL;
  return;
failed:
  if (message != NULL) message->base.release(&message->base);
  if (frame != NULL) frame->base.release(&frame->base);
  fprintf(stderr,
      "Gormlin UA branding renderer outcome=failed browser_id=%d cause=%s\n",
      id, cause);
  return;
}

static int branding_suffix_valid(const char* value) {
  size_t i;
  if (value == NULL || strncmp(value, " Gormlin/", 9) != 0 ||
      value[9] == 0) return 0;
  for (i = 9; value[i] != 0; i++)
    if (!((value[i] >= 'a' && value[i] <= 'z') ||
          (value[i] >= 'A' && value[i] <= 'Z') ||
          (value[i] >= '0' && value[i] <= '9') || value[i] == '.' ||
          value[i] == '-' || value[i] == '_' || value[i] == '+')) return 0;
  return i < BRANDING_SUFFIX_CAP;
}

static int branding_page_store(int browser_id, int enabled,
                                const char* suffix, int created) {
  int i, free_slot = -1;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++) {
    if (g_branding_pages[i].browser_id == browser_id) {
      g_branding_pages[i].refs += created;
      g_branding_pages[i].enabled = enabled;
      g_branding_pages[i].suffix[0] = 0;
      if (enabled) strcpy(g_branding_pages[i].suffix, suffix);
      return 1;
    }
    if (free_slot < 0 && g_branding_pages[i].browser_id == 0) free_slot = i;
  }
  if (free_slot < 0 || browser_id <= 0) return 0;
  g_branding_pages[free_slot].browser_id = browser_id;
  g_branding_pages[free_slot].refs = created;
  g_branding_pages[free_slot].enabled = enabled;
  if (enabled) strcpy(g_branding_pages[free_slot].suffix, suffix);
  return 1;
}

int shim_branding_page_from_extra_info(cef_browser_t* browser,
                                       cef_dictionary_value_t* extra_info) {
  cef_string_t enabled_key, suffix_key;
  cef_string_userfree_t suffix = NULL;
  char value[BRANDING_SUFFIX_CAP] = {0};
  int enabled, id, ok = 0;
  if (browser == NULL || extra_info == NULL ||
      browser->get_identifier == NULL) return 0;
  shim_set_str(&enabled_key, SHIM_UTF16_LITERAL("gormlin_brand_enabled"), 21);
  shim_set_str(&suffix_key, SHIM_UTF16_LITERAL("gormlin_brand_suffix"), 20);
  if (extra_info->get_type(extra_info, &enabled_key) != VTYPE_INT) return 0;
  enabled = extra_info->get_int(extra_info, &enabled_key);
  if (enabled != 0 && enabled != 1) return 0;
  if (extra_info->get_type(extra_info, &suffix_key) != VTYPE_STRING) return 0;
  suffix = extra_info->get_string(extra_info, &suffix_key);
  if (suffix == NULL || suffix->length >= sizeof(value)) goto done;
  for (size_t i = 0; i < suffix->length; i++) {
    if (suffix->str[i] > 0x7f) goto done;
    value[i] = (char)suffix->str[i];
  }
  value[suffix->length] = 0;
  if (enabled && !branding_suffix_valid(value)) goto done;
  id = browser->get_identifier(browser);
  ok = branding_page_store(id, enabled, value, 1);
  if (ok) shim_branding_context_policy_updated(id);
done:
  if (suffix != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)suffix);
  return ok;
}

int shim_branding_page_config(cef_browser_t* browser, int* enabled,
                              char suffix[128]) {
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  int i;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++) {
    if (g_branding_pages[i].browser_id != id) continue;
    *enabled = g_branding_pages[i].enabled;
    strcpy(suffix, g_branding_pages[i].suffix);
    return 1;
  }
  return 0;
}

int shim_branding_page_allowed(cef_browser_t* browser) {
  int enabled = 0;
  char suffix[BRANDING_SUFFIX_CAP];
  return shim_branding_page_config(browser, &enabled, suffix) && enabled;
}

int shim_branding_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* list = NULL;
  unsigned short* wide = NULL;
  char suffix[BRANDING_SUFFIX_CAP] = {0};
  int enabled = 0, length = 0, id;
  (void)frame;
  if (source != PID_BROWSER || browser == NULL || message == NULL ||
      !shim_read_name_is(message, "gormlin.brand.policy.v1")) return 0;
  id = browser->get_identifier != NULL ? browser->get_identifier(browser) : -1;
  if (message->get_argument_list != NULL)
    list = message->get_argument_list(message);
  if (list == NULL || list->get_size(list) != 2 ||
      !shim_read_arg_int(list, 0, &enabled) || (enabled != 0 && enabled != 1) ||
      shim_read_arg_text(list, 1, BRANDING_SUFFIX_CAP - 1, &wide, &length) != 0)
    goto invalid;
  if (enabled) {
    int i;
    if (length <= 0 || length >= BRANDING_SUFFIX_CAP) goto invalid;
    for (i = 0; i < length; i++) {
      if (wide[i] > 0x7f) goto invalid;
      suffix[i] = (char)wide[i];
    }
    suffix[length] = 0;
    if (!branding_suffix_valid(suffix)) goto invalid;
  }
  if (!branding_page_store(id, enabled, suffix, 0)) {
    shim_branding_policy_report(browser, frame, "renderer_policy_registry_full");
    goto done;
  }
  shim_branding_context_policy_updated(id);
  goto done;
invalid:
  enabled = 0;
  suffix[0] = 0;
  if (id > 0) branding_page_store(id, 0, suffix, 0);
  shim_branding_policy_report(browser, frame, "renderer_policy_message_invalid");
done:
  free(wide);
  if (list != NULL) list->base.release(&list->base);
  return 1;
}

void shim_branding_render_retire(int browser_id) {
  int i;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++) {
    if (g_branding_pages[i].browser_id != browser_id) continue;
    if (g_branding_pages[i].refs > 1) {
      g_branding_pages[i].refs--; /* a replacement browser still lives */
      return;
    }
    memset(&g_branding_pages[i], 0, sizeof(g_branding_pages[i]));
  }
  shim_branding_context_retire(browser_id);
}
