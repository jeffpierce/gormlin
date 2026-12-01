//go:build windows || darwin || linux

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

static int named_artifact_frame(cef_frame_t* frame) {
  cef_string_userfree_t name;
  int matches = 0;
  if (frame == NULL || frame->get_name == NULL) return 0;
  name = frame->get_name(frame);
  if (name != NULL && name->str != NULL && name->length == 24 &&
      memcmp(name->str, SHIM_UTF16_LITERAL("gormlin-artifact-preview"),
             24 * sizeof(unsigned short)) == 0)
    matches = 1;
  if (name != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)name);
  return matches;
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
  unsigned short frame_id[FRAME_ID_CAP], code[96];
  static const char ascii[] =
      "window.dispatchEvent(new Event('gormlin-artifact-navigation-blocked'));";
  int len = copy_frame_id(frame, frame_id), i, browser_id = current_browser_id(browser);
  int handle = shim_table_find_by_browser_id(browser_id);
  cef_frame_t* main = browser != NULL && browser->get_main_frame != NULL
                          ? browser->get_main_frame(browser)
                          : NULL;
  for (i = 0; i < (int)sizeof(ascii); i++) code[i] = (unsigned char)ascii[i];
  if (main != NULL) {
    if (main->execute_java_script != NULL) {
      cef_string_t script;
      shim_set_str(&script, code, (int)sizeof(ascii) - 1);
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
