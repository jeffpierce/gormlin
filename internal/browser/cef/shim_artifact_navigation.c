//go:build windows || darwin || linux

#include <stdio.h>
#include "shim_internal.h"

#define ARTIFACT_FRAME_CAP 256
#define FRAME_ID_CAP 512

typedef struct {
  int browser_id;
  int frame_len;
  unsigned short frame_id[FRAME_ID_CAP];
} artifact_frame_t;

static artifact_frame_t g_artifact_frames[ARTIFACT_FRAME_CAP];

static int current_browser_id(cef_browser_t* browser) {
  return browser != NULL && browser->get_identifier != NULL
             ? browser->get_identifier(browser)
             : -1;
}

static int copy_frame_id(cef_frame_t* frame, unsigned short* out) {
  cef_string_userfree_t id;
  int len;
  if (frame == NULL || frame->get_identifier == NULL) return 0;
  id = frame->get_identifier(frame);
  len = id != NULL && id->str != NULL ? (int)id->length : 0;
  if (len > FRAME_ID_CAP) len = FRAME_ID_CAP;
  if (len > 0) memcpy(out, id->str, (size_t)len * sizeof(unsigned short));
  if (id != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)id);
  return len;
}

/* Each artifact iframe is named "gormlin-artifact-preview-" plus a per-frame
 * suffix (ArtifactContent.tsx), so a blocked navigation can say which frame it was. */
#define FRAME_NAME_PREFIX "gormlin-artifact-preview-"
#define FRAME_NAME_PREFIX_LEN 25
#define FRAME_NAME_CAP 96

/* Copies the frame's name into out as ASCII [A-Za-z0-9_-] only; returns its
 * length, or 0 when the frame has no name or the name has any other character. */
static int copy_frame_name(cef_frame_t* frame, char* out) {
  cef_string_userfree_t name;
  int i, len = 0;
  if (frame == NULL || frame->get_name == NULL) return 0;
  name = frame->get_name(frame);
  if (name != NULL && name->str != NULL && name->length > 0 &&
      name->length < FRAME_NAME_CAP) {
    len = (int)name->length;
    for (i = 0; i < len; i++) {
      unsigned short c = name->str[i];
      if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
            (c >= '0' && c <= '9') || c == '-' || c == '_')) {
        len = 0;
        break;
      }
      out[i] = (char)c;
    }
  }
  if (len > 0) out[len] = 0;
  if (name != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)name);
  return len;
}

static int named_artifact_frame(cef_frame_t* frame) {
  char name[FRAME_NAME_CAP];
  int len = copy_frame_name(frame, name);
  return len > FRAME_NAME_PREFIX_LEN &&
         memcmp(name, FRAME_NAME_PREFIX, FRAME_NAME_PREFIX_LEN) == 0;
}
static int tracked_artifact_frame(int browser_id, const unsigned short* id,
                                  int len) {
  int i;
  for (i = 0; i < ARTIFACT_FRAME_CAP; i++) {
    artifact_frame_t* row = &g_artifact_frames[i];
    if (row->browser_id == browser_id && row->frame_len == len && len > 0 &&
        memcmp(row->frame_id, id, (size_t)len * sizeof(unsigned short)) == 0)
      return i;
  }
  return -1;
}

static int remember_artifact_frame(int browser_id, const unsigned short* id,
                                   int len) {
  int i, free_slot = -1;
  if (len <= 0 || len > FRAME_ID_CAP) return 0;
  if (tracked_artifact_frame(browser_id, id, len) >= 0) return 1;
  for (i = 0; i < ARTIFACT_FRAME_CAP; i++) {
    if (g_artifact_frames[i].frame_len == 0) {
      free_slot = i;
      break;
    }
  }
  if (free_slot < 0) return 0;
  g_artifact_frames[free_slot].browser_id = browser_id;
  g_artifact_frames[free_slot].frame_len = len;
  memcpy(g_artifact_frames[free_slot].frame_id, id,
         (size_t)len * sizeof(unsigned short));
  return 1;
}

static int url_is_srcdoc(const unsigned short* url, int len) {
  return len == 12 && shim_utf16_has_prefix(url, len, "about:srcdoc");
}

static void notify_blocked(cef_browser_t* browser, cef_frame_t* frame) {
  unsigned short frame_id[FRAME_ID_CAP], code[256];
  char name[FRAME_NAME_CAP], ascii[256];
  int len = copy_frame_id(frame, frame_id), i, n, browser_id = current_browser_id(browser);
  int handle = shim_table_find_by_browser_id(browser_id);
  cef_frame_t* main = browser != NULL && browser->get_main_frame != NULL
                          ? browser->get_main_frame(browser)
                          : NULL;
  /* The event names the frame, so only that frame's viewer reports it. */
  if (copy_frame_name(frame, name) == 0) name[0] = 0;
  n = snprintf(ascii, sizeof(ascii),
               "window.dispatchEvent(new CustomEvent("
               "'gormlin-artifact-navigation-blocked',{detail:{frame:'%s'}}));",
               name);
  if (n < 0 || n >= (int)sizeof(ascii)) n = 0;
  for (i = 0; i < n; i++) code[i] = (unsigned char)ascii[i];
  if (main != NULL) {
    if (n > 0 && main->execute_java_script != NULL) {
      cef_string_t script;
      shim_set_str(&script, code, n);
      main->execute_java_script(main, &script, NULL, 0);
      if (script.dtor != NULL) script.dtor(script.str);
    }
    main->base.release(&main->base);
  }
  goCefArtifactNavigationBlocked(handle, browser_id, frame_id, len);
}
int shim_artifact_navigation_before_browse(cef_browser_t* browser,
                                           cef_frame_t* frame,
                                           cef_request_t* request) {
  unsigned short id[FRAME_ID_CAP];
  cef_string_userfree_t raw_url;
  int browser_id = current_browser_id(browser), len = copy_frame_id(frame, id);
  int named = named_artifact_frame(frame);
  int tracked = tracked_artifact_frame(browser_id, id, len) >= 0;
  int url_len = 0, truncated = 0, allow_srcdoc;
  unsigned short url[FRAME_ID_CAP];
  if (!named && !tracked) return 0;
  raw_url = request != NULL && request->get_url != NULL
                ? request->get_url(request)
                : NULL;
  if (raw_url != NULL && raw_url->str != NULL) {
    url_len = (int)raw_url->length;
    if (url_len > FRAME_ID_CAP) {
      url_len = FRAME_ID_CAP;
      truncated = 1;
    }
    memcpy(url, raw_url->str, (size_t)url_len * sizeof(unsigned short));
  }
  if (raw_url != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)raw_url);
  allow_srcdoc = !truncated && url_is_srcdoc(url, url_len);
  if (allow_srcdoc && (tracked || (named && remember_artifact_frame(browser_id, id, len))))
    return 0;
  notify_blocked(browser, frame);
  return 1;
}

void shim_artifact_navigation_frame_destroyed(cef_browser_t* browser,
                                               cef_frame_t* frame) {
  unsigned short id[FRAME_ID_CAP];
  int i, browser_id = current_browser_id(browser), len = copy_frame_id(frame, id);
  int found = tracked_artifact_frame(browser_id, id, len);
  if (found < 0) return;
  for (i = found; i < ARTIFACT_FRAME_CAP - 1; i++) {
    g_artifact_frames[i] = g_artifact_frames[i + 1];
    if (g_artifact_frames[i].frame_len == 0) break;
  }
  memset(&g_artifact_frames[ARTIFACT_FRAME_CAP - 1], 0,
         sizeof(g_artifact_frames[0]));
}
