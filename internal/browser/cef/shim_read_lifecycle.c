//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"

extern void goCefReadLifecycle(int phase, int browser_id,
    const unsigned short* frame, int frame_len,
    const unsigned short* renderer, int renderer_len,
    const unsigned short* context, int context_len);

void shim_read_lifecycle_notice(cef_browser_t* browser, cef_frame_t* frame,
                                cef_list_value_t* list) {
  unsigned short *fid = NULL, *renderer = NULL, *context = NULL;
  int fid_len = 0, renderer_len = 0, context_len = 0, phase = 0, bid = 0;
  cef_string_userfree_t actual = NULL;
  if (list == NULL || list->get_size(list) != 5 || browser == NULL ||
      frame == NULL || frame->get_identifier == NULL) return;
  if (!shim_read_arg_int(list, 0, &phase) || (phase != 1 && phase != 2) ||
      !shim_read_arg_int(list, 1, &bid) || bid != browser->get_identifier(browser) ||
      shim_read_arg_text(list, 2, READ_FRAME_CAP, &fid, &fid_len) != 0 ||
      shim_read_arg_text(list, 3, READ_TOKEN_CAP, &renderer, &renderer_len) != 0 ||
      shim_read_arg_text(list, 4, READ_TOKEN_CAP, &context, &context_len) != 0)
    goto done;
  actual = frame->get_identifier(frame);
  if (actual != NULL && actual->length == (size_t)fid_len && fid_len > 0 &&
      memcmp(actual->str, fid, (size_t)fid_len * sizeof(unsigned short)) == 0)
    goCefReadLifecycle(phase, bid, fid, fid_len, renderer, renderer_len, context, context_len);
done:
  if (actual != NULL) p_cef_string_userfree_utf16_free((void*)actual);
  free(fid); free(renderer); free(context);
}
