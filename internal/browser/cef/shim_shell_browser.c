//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"
#include "shim_shell_menu.h"

static int g_bound = 0;
static unsigned short g_renderer[READ_TOKEN_CAP], g_context[READ_TOKEN_CAP];
static int g_shell_renderer_len = 0, g_shell_context_len = 0;

static void clear_generation(int handle) {
  g_shell_renderer_len = 0;
  g_shell_context_len = 0;
  shim_shell_menu_reset(handle);
}

void shim_shell_navigation(int handle) {
  if (handle == g_bound) clear_generation(handle);
}

void shim_shell_retire(int handle, int reason) {
  if (handle != g_bound) return;
  g_bound = 0;
  clear_generation(handle);
  goCefShellRetired(handle, reason);
}

int shim_shell_bind(int handle) {
  if (handle <= 0 || !shim_table_get(handle) ||
      (g_bound != 0 && g_bound != handle)) return 1;
  g_bound = handle;
  clear_generation(handle);
  return 0;
}

static int same_main_frame(cef_browser_t* browser, cef_frame_t* frame) {
  cef_frame_t* main;
  cef_string_userfree_t a, b;
  int same;
  if (browser == NULL || frame == NULL || frame->is_main == NULL ||
      !frame->is_main(frame) || browser->get_main_frame == NULL)
    return 0;
  main = browser->get_main_frame(browser);
  if (main == NULL) return 0;
  a = frame->get_identifier != NULL ? frame->get_identifier(frame) : NULL;
  b = main->get_identifier != NULL ? main->get_identifier(main) : NULL;
  same = a != NULL && b != NULL && a->length == b->length &&
         memcmp(a->str, b->str, a->length * sizeof(unsigned short)) == 0;
  if (a != NULL) p_cef_string_userfree_utf16_free((void*)a);
  if (b != NULL) p_cef_string_userfree_utf16_free((void*)b);
  main->base.release(&main->base);
  return same;
}

static int live_shell(int handle, cef_browser_t* browser,
                      cef_frame_t* frame) {
  return handle == g_bound && shim_table_get(handle) != NULL &&
         same_main_frame(browser, frame) &&
         shim_frame_url_has_prefix(frame, SHELL_URL_PREFIX);
}

int shim_shell_is_bound(int handle) { return handle != 0 && handle == g_bound; }

static int token_same(const unsigned short* renderer, int renderer_len,
                      const unsigned short* context, int context_len) {
  return renderer_len > 0 && context_len > 0 &&
         renderer_len == g_shell_renderer_len && context_len == g_shell_context_len &&
         memcmp(renderer, g_renderer, renderer_len * sizeof(unsigned short)) == 0 &&
         memcmp(context, g_context, context_len * sizeof(unsigned short)) == 0;
}

int shim_shell_browser_message(cef_browser_t* browser, cef_frame_t* frame,
                               cef_process_id_t source,
                               cef_process_message_t* message) {
  cef_list_value_t* args;
  unsigned short *renderer = NULL, *context = NULL;
  shell_wire_view_t wire;
  int rl = 0, cl = 0, handle, activation, inbound, surface, reason = 0;
  if (message == NULL) return 0;
  activation = shim_read_name_is(message, "gormlin.shell.context.v1");
  inbound = shim_read_name_is(message, "gormlin.shell.in.shared.v1");
  surface = shim_read_name_is(message, "gormlin.shell.menu_surface.v1");
  if (!activation && !inbound && !surface) return 0;
  handle = browser != NULL && browser->get_identifier != NULL
               ? shim_table_find_by_browser_id(browser->get_identifier(browser)) : 0;
  if (source != PID_RENDERER || message->get_argument_list == NULL ||
      !live_shell(handle, browser, frame)) {
    goCefShellRejected(handle, 1);
    return 1;
  }
  if (inbound) {
    if (!shim_shell_wire_read(message, &wire)) {
      goCefShellRejected(handle, 4);
      return 1;
    }
    if (!token_same(wire.renderer, wire.renderer_len,
                    wire.context, wire.context_len))
      goCefShellRejected(handle, 3);
    else
      goCefShellInbound(handle, wire.body, wire.body_len);
    shim_shell_wire_release(&wire);
    return 1;
  }
  if (surface) {
    int token = 0, count = 0;
    shim_shell_menu_reset(handle);
    args = message->get_argument_list(message);
    if (args == NULL || args->get_size(args) < 4u ||
        shim_read_arg_text(args, 0, READ_TOKEN_CAP, &renderer, &rl) != 0 ||
        shim_read_arg_text(args, 1, READ_TOKEN_CAP, &context, &cl) != 0 ||
        !shim_read_arg_int(args, 2, &token) ||
        !shim_read_arg_int(args, 3, &count)) {
      reason = 2;
      goto done;
    }
    if (!token_same(renderer, rl, context, cl)) {
      goCefShellRejected(handle, 3);
      goto surface_done;
    }
    if (!shim_shell_menu_store(handle, args, token, count, 4u)) {
      reason = 2;
      goto done;
    }
surface_done:
    if (reason != 0) goCefShellRejected(handle, reason);
    if (args != NULL) args->base.release(&args->base);
    free(renderer); free(context);
    return 1;
  }
  args = message->get_argument_list(message);
  if (args == NULL || args->get_size(args) != 2u ||
      shim_read_arg_text(args, 0, READ_TOKEN_CAP, &renderer, &rl) != 0 ||
      shim_read_arg_text(args, 1, READ_TOKEN_CAP, &context, &cl) != 0) {
    reason = 2;
    goto done;
  }
  if (rl == 0 || cl == 0) { reason = 2; goto done; }
  memcpy(g_renderer, renderer, rl * sizeof(unsigned short));
  memcpy(g_context, context, cl * sizeof(unsigned short));
  g_shell_renderer_len = rl;
  g_shell_context_len = cl;
  goCefShellActivated(handle);
done:
  if (reason != 0) goCefShellRejected(handle, reason);
  if (args != NULL) args->base.release(&args->base);
  free(renderer); free(context);
  return 1;
}

int shim_shell_post(int handle, const unsigned short* body, int len) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_frame_t* frame;
  cef_process_message_t* message;
  int result = 0;
  if (browser == NULL || len < 0 || len > SHELL_MAX_UNITS ||
      (len > 0 && body == NULL)) return 4;
  frame = browser->get_main_frame != NULL ? browser->get_main_frame(browser) : NULL;
  if (frame == NULL) return 1;
  if (!live_shell(handle, browser, frame) || g_shell_context_len == 0) {
    frame->base.release(&frame->base);
    return 2;
  }
  message = shim_shell_wire_build("gormlin.shell.out.shared.v1",
      g_renderer, g_shell_renderer_len, g_context, g_shell_context_len,
      body, len);
  if (message == NULL) { frame->base.release(&frame->base); return 5; }
  frame->send_process_message(frame, PID_RENDERER, message);
  result = 1;
  frame->base.release(&frame->base);
  return result ? 0 : 5;
}
