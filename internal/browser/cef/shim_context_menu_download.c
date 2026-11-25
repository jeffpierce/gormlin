//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_image_capi.h"

#define IMAGE_OPERATION_CAP 128
/* Copy image takes any image a page shows, up to a 200 MP phone photo as PNG; the base64 form still fits one renderer message. */
#define IMAGE_PNG_CAP (128 * 1024 * 1024)
#define IMAGE_BASE64_CAP (((IMAGE_PNG_CAP + 2) / 3) * 4)

typedef struct {
  cef_download_image_callback_t callback;
  LONG refs;
  int handle;
  int operation_len;
  long long frame_id;
  unsigned short operation[IMAGE_OPERATION_CAP];
  cef_frame_t* frame;
} image_download_t;

static void CEF_CALLBACK image_download_add_ref(cef_base_ref_counted_t* base) {
  InterlockedIncrement(&((image_download_t*)base)->refs);
}

static LONG image_download_ref_count(image_download_t* request) {
#if defined(_WIN32) && !defined(__APPLE__)
  return InterlockedCompareExchange(&request->refs, 0, 0);
#else
  return __atomic_load_n(&request->refs, __ATOMIC_SEQ_CST);
#endif
}

static int CEF_CALLBACK image_download_release(cef_base_ref_counted_t* base) {
  image_download_t* request = (image_download_t*)base;
  LONG refs = InterlockedDecrement(&request->refs);
  if (refs == 0) {
    cef_frame_t* frame = request->frame;
    request->frame = NULL;
    if (frame != NULL) frame->base.release(&frame->base);
    free(request);
    return 1;
  }
  return 0;
}

static int CEF_CALLBACK image_download_has_one_ref(cef_base_ref_counted_t* base) {
  LONG refs = image_download_ref_count((image_download_t*)base);
  return refs == 1;
}

static int CEF_CALLBACK image_download_has_at_least_one_ref(
    cef_base_ref_counted_t* base) {
  LONG refs = image_download_ref_count((image_download_t*)base);
  return refs >= 1;
}

static int encode_png_base64(const unsigned char* input, size_t length,
                             unsigned short** output, int* output_len) {
  static const char alphabet[] =
      "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
  size_t encoded_len = ((length + 2) / 3) * 4;
  unsigned short* wide;
  size_t i, out = 0;
  if (input == NULL || output == NULL || output_len == NULL ||
      length == 0 || length > IMAGE_PNG_CAP || encoded_len > IMAGE_BASE64_CAP)
    return 0;
  wide = (unsigned short*)calloc(encoded_len + 1, sizeof(unsigned short));
  if (wide == NULL) return 0;
  for (i = 0; i < length; i += 3) {
    unsigned int a = input[i];
    unsigned int b = i + 1 < length ? input[i + 1] : 0;
    unsigned int c = i + 2 < length ? input[i + 2] : 0;
    wide[out++] = (unsigned short)alphabet[(a >> 2) & 63];
    wide[out++] = (unsigned short)alphabet[((a << 4) | (b >> 4)) & 63];
    wide[out++] = (unsigned short)(i + 1 < length
        ? alphabet[((b << 2) | (c >> 6)) & 63] : '=');
    wide[out++] = (unsigned short)(i + 2 < length ? alphabet[c & 63] : '=');
  }
  *output = wide;
  *output_len = (int)encoded_len;
  return 1;
}

static void CEF_CALLBACK image_download_finished(
    cef_download_image_callback_t* self, const cef_string_t* image_url,
    int http_status, cef_image_t* image) {
  image_download_t* request = (image_download_t*)self;
  cef_binary_value_t* png = NULL;
  unsigned char* data = NULL;
  unsigned short* base64 = NULL;
  int base64_len = 0, width = 0, height = 0, sent = 0;
  size_t png_len = 0, read = 0;
  static const unsigned short empty[] = {0};
  const unsigned short* unavailable = SHIM_UTF16_LITERAL("image_unavailable");
  const unsigned short* too_large = SHIM_UTF16_LITERAL("image_too_large");
  const unsigned short* no_image_cause = SHIM_UTF16_LITERAL("download_image_no_result");
  const unsigned short* png_encode_cause = SHIM_UTF16_LITERAL("png_encoding_unavailable");
  const unsigned short* too_large_cause = SHIM_UTF16_LITERAL("png_too_large");
  const unsigned short* send_cause = SHIM_UTF16_LITERAL("renderer_message_refused");
  int outcome_len = 0, cause_len = 0;
  const unsigned short *outcome = empty, *cause = empty;
  (void)image_url;
  (void)http_status;
  if (image != NULL && image->get_as_png != NULL)
    png = image->get_as_png(image, 1.0f, 1, &width, &height);
  if (png == NULL || png->get_size == NULL || png->get_data == NULL) {
    outcome = unavailable; outcome_len = shim_utf16_length(unavailable);
    cause = no_image_cause; cause_len = shim_utf16_length(no_image_cause);
  } else {
    png_len = png->get_size(png);
    if (png_len > IMAGE_PNG_CAP) {
      outcome = too_large; outcome_len = shim_utf16_length(too_large);
      cause = too_large_cause; cause_len = shim_utf16_length(too_large_cause);
    } else if (png_len == 0 || width <= 0 || height <= 0) {
      outcome = unavailable; outcome_len = shim_utf16_length(unavailable);
      cause = png_encode_cause; cause_len = shim_utf16_length(png_encode_cause);
    } else {
      data = (unsigned char*)malloc(png_len);
      if (data != NULL) read = png->get_data(png, data, png_len, 0);
      if (data == NULL || read != png_len ||
          !encode_png_base64(data, png_len, &base64, &base64_len)) {
        outcome = unavailable; outcome_len = shim_utf16_length(unavailable);
        cause = png_encode_cause; cause_len = shim_utf16_length(png_encode_cause);
      }
    }
  }
  if (outcome_len == 0) {
    sent = shim_context_menu_effect_send(request->frame, request->operation,
        request->operation_len, SHIM_CONTEXT_CLIPBOARD_IMAGE, base64, base64_len,
        empty, 0, empty, 0, (int)png_len, width, height);
  } else {
    sent = shim_context_menu_effect_send(request->frame, request->operation,
        request->operation_len, SHIM_CONTEXT_CLIPBOARD_IMAGE, empty, 0,
        outcome, outcome_len, cause, cause_len, 0, 0, 0);
  }
  if (!sent)
    shim_context_menu_effect_fail(request->handle, request->frame_id,
        request->operation, request->operation_len,
        SHIM_CONTEXT_CLIPBOARD_IMAGE, send_cause,
        shim_utf16_length(send_cause));
  if (png != NULL) png->base.release(&png->base);
  if (image != NULL) image->base.release(&image->base);
  free(data);
  free(base64);
}

int shim_context_menu_image_start(int handle, long long frame_id,
    const unsigned short* operation, int operation_len,
    const unsigned short* url, int url_len) {
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host = NULL;
  cef_frame_t* frame = NULL;
  cef_string_t image_url = {0};
  image_download_t* request = NULL;
  int started = 0;
  if (browser == NULL || browser->get_main_frame == NULL ||
      browser->get_host == NULL || operation == NULL || operation_len <= 0 ||
      operation_len >= IMAGE_OPERATION_CAP || url == NULL || url_len <= 0)
    goto done;
  frame = browser->get_main_frame(browser);
  if (frame == NULL || frame->send_process_message == NULL) goto done;
  host = browser->get_host(browser);
  if (host == NULL || host->download_image == NULL) goto done;
  request = (image_download_t*)calloc(1, sizeof(*request));
  if (request == NULL) goto done;
  request->callback.base.size = sizeof(request->callback);
  request->callback.base.add_ref = image_download_add_ref;
  request->callback.base.release = image_download_release;
  request->callback.base.has_one_ref = image_download_has_one_ref;
  request->callback.base.has_at_least_one_ref =
      image_download_has_at_least_one_ref;
  request->refs = 1;
  request->handle = handle;
  request->frame_id = frame_id;
  request->operation_len = operation_len;
  memcpy(request->operation, operation,
         (size_t)operation_len * sizeof(unsigned short));
  request->frame = frame;
  frame = NULL;
  request->callback.on_download_image_finished = image_download_finished;
  shim_set_str(&image_url, url, url_len);
  /* CEF 154: download_image takes the callback's one owned reference. Its
   * final release owns the captured frame even if completion does not run. */
  host->download_image(host, &image_url, 0, 0, 0, &request->callback);
  request = NULL;
  started = 1;
done:
  if (request != NULL) {
    request->callback.base.release(&request->callback.base);
  }
  if (frame != NULL) frame->base.release(&frame->base);
  if (host != NULL) host->base.release(&host->base);
  return started ? 0 : 1;
}
