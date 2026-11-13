//go:build windows || darwin || linux

#include "shim_context_menu_search.h"
#include "shim_internal.h"

/* The label shows the selection the way Chrome's does: line breaks and runs of
 * white space become one space, both ends are trimmed, and a selection longer
 * than 50 characters is cut and ends with an ellipsis. Menus read '&' as a
 * keyboard-mnemonic marker, so every '&' is doubled to show as itself. The
 * search itself uses the whole selection (cmd/gormlin/browser_context_tab.go). */
enum { SELECTION_SHOWN_MAX = 50 };

static int blank(unsigned short c) {
  return c <= 0x20 || c == 0x7f || c == 0x85 || c == 0xa0 ||
         (c >= 0x2000 && c <= 0x200a) || c == 0x2028 || c == 0x2029 ||
         c == 0x202f || c == 0x205f || c == 0x3000 || c == 0xfeff;
}

static int high_surrogate(unsigned short c) { return c >= 0xd800 && c <= 0xdbff; }
static int low_surrogate(unsigned short c) { return c >= 0xdc00 && c <= 0xdfff; }

static int put(unsigned short* out, int at, int capacity, unsigned short c) {
  if (at < capacity) out[at] = c;
  return at + 1;
}

static void release_text(cef_string_userfree_t value) {
  if (value != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)value);
}

int shim_context_menu_search_label(cef_context_menu_params_t* params,
                                   unsigned short* label, int capacity) {
  const unsigned short* prefix = SHIM_UTF16_LITERAL("Search the web for “");
  cef_string_userfree_t selection;
  const unsigned short* text;
  size_t i, length;
  int at = 0, shown = 0, space = 0, cut = 0;
  if (params == NULL || params->get_selection_text == NULL || label == NULL ||
      capacity <= 0) return 0;
  selection = params->get_selection_text(params);
  if (selection == NULL || selection->str == NULL || selection->length == 0) {
    release_text(selection);
    return 0;
  }
  text = (const unsigned short*)selection->str;
  length = selection->length;
  for (; *prefix != 0; prefix++) at = put(label, at, capacity, *prefix);
  for (i = 0; i < length; i++) {
    unsigned short c = text[i];
    int units = high_surrogate(c) && i + 1 < length && low_surrogate(text[i + 1]) ? 2 : 1;
    if (blank(c)) {
      space = shown > 0;
      continue;
    }
    if (shown + space + units > SELECTION_SHOWN_MAX) {
      cut = 1;
      break;
    }
    if (space) at = put(label, at, capacity, ' ');
    shown += space + units;
    space = 0;
    if (c == '&') at = put(label, at, capacity, '&');
    at = put(label, at, capacity, c);
    if (units == 2) at = put(label, at, capacity, text[++i]);
  }
  release_text(selection);
  if (shown == 0) return 0;
  if (cut) at = put(label, at, capacity, 0x2026);
  at = put(label, at, capacity, 0x201d);
  return at <= capacity ? at : 0;
}
