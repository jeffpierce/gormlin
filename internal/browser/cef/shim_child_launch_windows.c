//go:build windows

#include "shim_internal.h"
#include "shim_child_process_windows.h"
#include "shim_webrtc.h"

/* Browser process: CEF calls this before it starts each child process (on the
 * UI thread for a renderer, on the IO thread for the GPU process). The host
 * learns each child's type and the switches that set the GPU process's mode,
 * so a GPU process that keeps ending (every start after the first is a
 * relaunch) and the mode Chromium falls back to are in the host log instead of
 * only in cef.log. The command line is read; a renderer's also gets the name of
 * the memory that holds the WebRTC rules. */

extern void goCefChildLaunch(const unsigned short* type, int type_len, int flags,
                             const unsigned short* use_gl, int use_gl_len,
                             const unsigned short* use_angle, int use_angle_len);

enum {
  k_child_disable_gpu = 1,
  k_child_disable_gpu_compositing = 2,
};

static void ascii_string(const char* s, unsigned short* wide, int cap, cef_string_t* out) {
  int n = 0;
  while (s[n] != '\0' && n < cap) {
    wide[n] = (unsigned short)(unsigned char)s[n];
    n++;
  }
  shim_set_str(out, wide, n);
}

static int has_switch(cef_command_line_t* cl, const char* name) {
  unsigned short wide[48];
  cef_string_t sw;
  if (cl->has_switch == NULL) return 0;
  ascii_string(name, wide, 48, &sw);
  return cl->has_switch(cl, &sw) != 0;
}

static cef_string_userfree_t switch_value(cef_command_line_t* cl, const char* name) {
  unsigned short wide[48];
  cef_string_t sw;
  if (cl->get_switch_value == NULL) return NULL;
  ascii_string(name, wide, 48, &sw);
  return cl->get_switch_value(cl, &sw);
}

static const unsigned short* str_of(cef_string_userfree_t s) {
  return s == NULL ? NULL : (const unsigned short*)s->str;
}

static int len_of(cef_string_userfree_t s) {
  return s == NULL || s->str == NULL ? 0 : (int)s->length;
}

static void free_value(cef_string_userfree_t s) {
  if (s != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)s);
}

static void CEF_CALLBACK on_before_child_process_launch(
    cef_browser_process_handler_t* self, cef_command_line_t* command_line) {
  cef_string_userfree_t type, use_gl, use_angle;
  int flags = 0;
  (void)self;
  if (command_line == NULL) return;
  type = switch_value(command_line, "type");
  use_gl = switch_value(command_line, "use-gl");
  use_angle = switch_value(command_line, "use-angle");
  if (has_switch(command_line, "disable-gpu")) flags |= k_child_disable_gpu;
  if (has_switch(command_line, "disable-gpu-compositing")) flags |= k_child_disable_gpu_compositing;
  goCefChildLaunch(str_of(type), len_of(type), flags, str_of(use_gl), len_of(use_gl),
                   str_of(use_angle), len_of(use_angle));
  if (len_of(type) == 8 && memcmp(str_of(type), SHIM_UTF16_LITERAL("renderer"), 16) == 0)
    shim_rtc_shared_launch(command_line);
  free_value(type);
  free_value(use_gl);
  free_value(use_angle);
  /* CEF's C++ to C wrappers hand a reference with each callback argument. */
  command_line->base.release(&command_line->base);
}

void shim_child_launch_install(struct _cef_browser_process_handler_t* bph) {
  if (bph != NULL) bph->on_before_child_process_launch = on_before_child_process_launch;
}
