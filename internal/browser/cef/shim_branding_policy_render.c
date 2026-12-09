//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define BRANDING_PAGE_SLOTS 128
#define BRANDING_SUFFIX_CAP 128

typedef struct {
  int browser_id;
  int enabled;
  char suffix[BRANDING_SUFFIX_CAP];
} branding_page_t;

static branding_page_t g_branding_pages[BRANDING_PAGE_SLOTS];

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
                                const char* suffix) {
  int i, free_slot = -1;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++) {
    if (g_branding_pages[i].browser_id == browser_id) {
      g_branding_pages[i].enabled = enabled;
      g_branding_pages[i].suffix[0] = 0;
      if (enabled) strcpy(g_branding_pages[i].suffix, suffix);
      return 1;
    }
    if (free_slot < 0 && g_branding_pages[i].browser_id == 0) free_slot = i;
  }
  if (free_slot < 0 || browser_id <= 0) return 0;
  g_branding_pages[free_slot].browser_id = browser_id;
  g_branding_pages[free_slot].enabled = enabled;
  if (enabled) strcpy(g_branding_pages[free_slot].suffix, suffix);
  return 1;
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
  if (!branding_page_store(id, enabled, suffix))
    fprintf(stderr, "Gormlin UA branding renderer outcome=failed browser_id=%d cause=renderer_policy_registry_full\n", id);
  goto done;
invalid:
  enabled = 0;
  suffix[0] = 0;
  if (id > 0) branding_page_store(id, 0, suffix);
  fprintf(stderr, "Gormlin UA branding renderer outcome=failed browser_id=%d cause=renderer_policy_message_invalid\n", id);
done:
  free(wide);
  if (list != NULL) list->base.release(&list->base);
  return 1;
}

void shim_branding_render_retire(int browser_id) {
  int i;
  for (i = 0; i < BRANDING_PAGE_SLOTS; i++)
    if (g_branding_pages[i].browser_id == browser_id)
      memset(&g_branding_pages[i], 0, sizeof(g_branding_pages[i]));
}
