//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_image_capi.h"

extern void goCefFaviconImage(unsigned long long id, int status,
                             unsigned char* data, int length);
extern void goCefFaviconReleased(unsigned long long id);

typedef struct {
  cef_download_image_callback_t callback;
  LONG refs;
  unsigned long long id;
} favicon_image_t;

static void CEF_CALLBACK favicon_add_ref(cef_base_ref_counted_t* base) {
  InterlockedIncrement(&((favicon_image_t*)base)->refs);
}
static int CEF_CALLBACK favicon_release(cef_base_ref_counted_t* base) {
  favicon_image_t* request = (favicon_image_t*)base;
  if (InterlockedDecrement(&request->refs) != 0) return 0;
  goCefFaviconReleased(request->id);
  free(request);
  return 1;
}
static LONG favicon_refs(cef_base_ref_counted_t* base) {
#if defined(_WIN32) && !defined(__APPLE__)
  return InterlockedCompareExchange(&((favicon_image_t*)base)->refs, 0, 0);
#else
  return __atomic_load_n(&((favicon_image_t*)base)->refs, __ATOMIC_SEQ_CST);
#endif
}
static int CEF_CALLBACK favicon_one(cef_base_ref_counted_t* base) { return favicon_refs(base) == 1; }
static int CEF_CALLBACK favicon_any(cef_base_ref_counted_t* base) { return favicon_refs(base) >= 1; }

static void CEF_CALLBACK favicon_finished(cef_download_image_callback_t* self,
    const cef_string_t* url, int status, cef_image_t* image) {
  favicon_image_t* request = (favicon_image_t*)self;
  cef_binary_value_t* png = NULL;
  unsigned char* bytes = NULL;
  size_t length = 0;
  int width = 0, height = 0;
  (void)url;
  if (image != NULL && image->get_as_png != NULL)
    png = image->get_as_png(image, 1.0f, 1, &width, &height);
  if (png != NULL && png->get_size != NULL && png->get_data != NULL) {
    length = png->get_size(png);
    if (length > 0 && length <= 256 * 1024 && width > 0 && height > 0 &&
        width <= 256 && height <= 256) {
      bytes = (unsigned char*)malloc(length);
      if (bytes != NULL && png->get_data(png, bytes, length, 0) != length) {
        free(bytes); bytes = NULL;
      }
    }
  }
  goCefFaviconImage(request->id, status, bytes, bytes != NULL ? (int)length : 0);
  free(bytes);
  if (png != NULL) png->base.release(&png->base);
  if (image != NULL) image->base.release(&image->base);
}

int shim_favicon_image_start(int handle, unsigned long long id,
    const unsigned short* url, int url_len) {
  shim_slot_t* slot = shim_slot_get(handle);
  cef_browser_t* browser = shim_table_get(handle);
  cef_browser_host_t* host = NULL;
  cef_string_t address = {0};
  favicon_image_t* request;
  if (slot == NULL || slot->retiring || !shim_kind_is_host_readable(slot->context_kind) ||
      browser == NULL || browser->get_host == NULL || url == NULL || url_len <= 0)
    return 1;
  host = browser->get_host(browser);
  if (host == NULL) return 1;
  if (host->download_image == NULL) { host->base.release(&host->base); return 1; }
  request = (favicon_image_t*)calloc(1, sizeof(*request));
  if (request == NULL) { host->base.release(&host->base); return 1; }
  request->refs = 1;
  request->id = id;
  request->callback.base.size = sizeof(request->callback);
  request->callback.base.add_ref = favicon_add_ref;
  request->callback.base.release = favicon_release;
  request->callback.base.has_one_ref = favicon_one;
  request->callback.base.has_at_least_one_ref = favicon_any;
  request->callback.on_download_image_finished = favicon_finished;
  shim_set_str(&address, url, url_len);
  /* is_favicon=1 explicitly omits cookies in CEF 156. Use the browser's
   * ordinary image context, no host HTTP fallback, and its existing cache. */
  host->download_image(host, &address, 0, 64, 0, &request->callback);
  host->base.release(&host->base);
  return 0;
}
