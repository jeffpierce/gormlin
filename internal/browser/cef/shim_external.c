//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_external.h"

#include <wchar.h>

#define EXTERNAL_MAX_BYTES (32 * 1024 * 1024)

typedef struct {
  cef_resource_handler_t handler;
  int kind;
  int status;
  int body_len;
  int offset;
  /* Streaming objects (kind 2): the body stays in Go and is read per chunk. */
  unsigned long long handle;
  long long length;
  char mime[64];
  char disposition[256];
  char content_range[96];
  unsigned char body[];
} external_resource_t;

static cef_scheme_handler_factory_t* g_artifacts_factory = NULL;
static cef_scheme_handler_factory_t* g_objects_factory = NULL;
static int g_artifacts_registered = 0;
static int g_objects_registered = 0;

static void external_set_str(cef_string_t* out, const unsigned short* value) {
  shim_set_str(out, value, shim_utf16_length(value));
}

static void external_set_header(cef_response_t* response,
                                const unsigned short* name,
                                const unsigned short* value) {
  cef_string_t n, v;
  external_set_str(&n, name);
  external_set_str(&v, value);
  response->set_header_by_name(response, &n, &v, 1);
}

static int CEF_CALLBACK external_open(cef_resource_handler_t* self,
                                      cef_request_t* request,
                                      int* handle_request,
                                      cef_callback_t* callback) {
  (void)self;
  (void)request;
  (void)callback;
  if (handle_request != NULL) *handle_request = 1;
  return 1;
}

static void CEF_CALLBACK external_headers(cef_resource_handler_t* self,
                                          cef_response_t* response,
                                          int64_t* response_length,
                                          cef_string_t* redirect_url) {
  external_resource_t* resource = (external_resource_t*)self;
  unsigned short mime_units[64];
  unsigned short disposition_units[256];
  cef_string_t mime;
  int i, disposition_length;
  if (response_length != NULL)
    *response_length = resource->handle != 0 ? resource->length : resource->body_len;
  if (redirect_url != NULL) memset(redirect_url, 0, sizeof(*redirect_url));
  if (response == NULL) return;
  response->set_status(response, resource->status);
  for (i = 0; i < 63 && resource->mime[i] != 0; i++)
    mime_units[i] = (unsigned short)(unsigned char)resource->mime[i];
  shim_set_str(&mime, mime_units, i);
  response->set_mime_type(response, &mime);
  external_set_header(response, SHIM_UTF16_LITERAL("Access-Control-Allow-Origin"),
                      SHIM_UTF16_LITERAL("*"));
  if (resource->kind == 2 && (resource->status == 200 || resource->status == 206 ||
                              resource->status == 416))
    external_set_header(response, SHIM_UTF16_LITERAL("Accept-Ranges"),
                        SHIM_UTF16_LITERAL("bytes"));
  if (resource->kind == 2) {
    external_set_header(response, SHIM_UTF16_LITERAL("X-Content-Type-Options"),
                        SHIM_UTF16_LITERAL("nosniff"));
    /* The one labelled markup type: an SVG object may not run script if it is
     * ever navigated to (objectserve.SVGCSP). */
    if (strcmp(resource->mime, "image/svg+xml") == 0)
      external_set_header(response, SHIM_UTF16_LITERAL("Content-Security-Policy"),
                          SHIM_UTF16_LITERAL("sandbox; default-src 'none'; style-src 'unsafe-inline'"));
  }
  if (resource->content_range[0] != 0) {
    unsigned short range_units[96];
    int range_length;
    for (range_length = 0; range_length < 95 && resource->content_range[range_length] != 0;
         range_length++)
      range_units[range_length] = (unsigned short)(unsigned char)resource->content_range[range_length];
    range_units[range_length] = 0;
    external_set_header(response, SHIM_UTF16_LITERAL("Content-Range"), range_units);
  }
  if (resource->disposition[0] != 0) {
    for (disposition_length = 0;
         disposition_length < 255 && resource->disposition[disposition_length] != 0;
         disposition_length++)
      disposition_units[disposition_length] =
          (unsigned short)(unsigned char)resource->disposition[disposition_length];
    disposition_units[disposition_length] = 0;
    external_set_header(response, SHIM_UTF16_LITERAL("Content-Disposition"),
                        disposition_units);
  }
}

static int CEF_CALLBACK external_read(cef_resource_handler_t* self,
                                      void* data_out, int bytes_to_read,
                                      int* bytes_read,
                                      cef_resource_read_callback_t* callback) {
  external_resource_t* resource = (external_resource_t*)self;
  int remaining, count;
  (void)callback;
  if (bytes_read != NULL) *bytes_read = 0;
  if (bytes_read == NULL || data_out == NULL || bytes_to_read <= 0) return 0;
  if (resource->handle != 0) {
    int got = goCefExternalRead(resource->handle, data_out, bytes_to_read);
    if (got <= 0) {
      resource->handle = 0; /* Go closed the stream at its end or on error. */
      return 0;
    }
    *bytes_read = got;
    return 1;
  }
  remaining = resource->body_len - resource->offset;
  if (remaining <= 0) return 0;
  count = remaining < bytes_to_read ? remaining : bytes_to_read;
  memcpy(data_out, resource->body + resource->offset, (size_t)count);
  resource->offset += count;
  *bytes_read = count;
  return 1;
}

static void CEF_CALLBACK external_cancel(cef_resource_handler_t* self) {
  external_resource_t* resource = (external_resource_t*)self;
  if (resource->handle != 0) {
    goCefExternalClose(resource->handle, 2);
    resource->handle = 0;
  }
}

/* Runs once when CEF drops the last reference, covering a response CEF
 * abandoned without calling cancel. Closing an already closed handle is a no-op. */
static void external_destroy(void* self) {
  external_resource_t* resource = (external_resource_t*)self;
  if (resource->handle != 0) goCefExternalClose(resource->handle, 3);
}

static cef_resource_handler_t* CEF_CALLBACK external_create(
    cef_scheme_handler_factory_t* self, cef_browser_t* browser,
    cef_frame_t* frame, const cef_string_t* scheme_name,
    cef_request_t* request) {
  external_resource_t* resource;
  cef_string_userfree_t raw_url;
  unsigned char* body = NULL;
  char* mime = NULL;
  char* disposition = NULL;
  char* content_range = NULL;
  unsigned long long handle = 0;
  long long length = 0;
  int body_len = 0, status = 0, ok;
  int kind = self == g_artifacts_factory ? 1 : 2;
  (void)browser;
  (void)frame;
  (void)scheme_name;
  if (request == NULL || request->get_url == NULL) return NULL;
  raw_url = request->get_url(request);
  if (raw_url == NULL || raw_url->str == NULL || raw_url->length > 4096) {
    if (raw_url != NULL && p_cef_string_userfree_utf16_free != NULL)
      p_cef_string_userfree_utf16_free((void*)raw_url);
    return NULL;
  }
  if (kind == 2) {
    cef_string_userfree_t range_header = NULL;
    cef_string_t range_name;
    if (request->get_header_by_name != NULL) {
      external_set_str(&range_name, SHIM_UTF16_LITERAL("Range"));
      range_header = request->get_header_by_name(request, &range_name);
    }
    ok = goCefExternalOpen((const unsigned short*)raw_url->str, (int)raw_url->length,
                           range_header != NULL ? (const unsigned short*)range_header->str : NULL,
                           range_header != NULL ? (int)range_header->length : 0, &handle,
                           &length, &body, &body_len, &mime, &disposition, &content_range,
                           &status);
    if (range_header != NULL && p_cef_string_userfree_utf16_free != NULL)
      p_cef_string_userfree_utf16_free((void*)range_header);
  } else {
    ok = goCefExternalLookup((const unsigned short*)raw_url->str,
                             (int)raw_url->length, kind, &body, &body_len,
                             &mime, &disposition, &status);
  }
  if (p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)raw_url);
  if (!ok || body == NULL || body_len < 0 || body_len > EXTERNAL_MAX_BYTES ||
      mime == NULL || disposition == NULL || status < 100 || status > 599) {
    if (body != NULL) free(body);
    if (mime != NULL) free(mime);
    if (disposition != NULL) free(disposition);
    if (content_range != NULL) free(content_range);
    if (handle != 0) goCefExternalClose(handle, 2);
    return NULL;
  }
  resource = (external_resource_t*)shim_nav_rc_new_dtor(
      sizeof(cef_resource_handler_t), sizeof(external_resource_t) + (size_t)body_len,
      external_destroy);
  if (resource == NULL) {
    free(body);
    free(mime);
    free(disposition);
    if (content_range != NULL) free(content_range);
    if (handle != 0) goCefExternalClose(handle, 2);
    return NULL;
  }
  resource->kind = kind;
  resource->status = status;
  resource->body_len = body_len;
  strncpy(resource->mime, mime, sizeof(resource->mime) - 1);
  resource->mime[sizeof(resource->mime) - 1] = 0;
  strncpy(resource->disposition, disposition, sizeof(resource->disposition) - 1);
  resource->disposition[sizeof(resource->disposition) - 1] = 0;
  if (content_range != NULL) {
    strncpy(resource->content_range, content_range, sizeof(resource->content_range) - 1);
    resource->content_range[sizeof(resource->content_range) - 1] = 0;
    free(content_range);
  }
  resource->handle = handle;
  resource->length = length;
  memcpy(resource->body, body, (size_t)body_len);
  free(body);
  free(mime);
  free(disposition);
  resource->handler.open = external_open;
  resource->handler.get_response_headers = external_headers;
  resource->handler.read = external_read;
  resource->handler.cancel = external_cancel;
  return &resource->handler;
}

static cef_scheme_handler_factory_t* external_factory_new(void) {
  cef_scheme_handler_factory_t* factory =
      (cef_scheme_handler_factory_t*)shim_rc_new(sizeof(*factory));
  if (factory != NULL) factory->create = external_create;
  return factory;
}

int shim_external_register(cef_request_context_t* shell) {
  cef_string_t scheme, artifacts, objects;
  if (shell == NULL || shell->register_scheme_handler_factory == NULL) return 0;
  external_set_str(&scheme, SHIM_UTF16_LITERAL("https"));
  external_set_str(&artifacts, SHIM_UTF16_LITERAL("gormlin-artifacts"));
  external_set_str(&objects, SHIM_UTF16_LITERAL("gormlin-objects"));
  g_artifacts_factory = external_factory_new();
  g_objects_factory = external_factory_new();
  if (g_artifacts_factory == NULL || g_objects_factory == NULL) goto fail;
  g_artifacts_factory->base.add_ref(&g_artifacts_factory->base);
  if (!shell->register_scheme_handler_factory(shell, &scheme, &artifacts,
                                               g_artifacts_factory)) {
    goto fail;
  }
  g_artifacts_registered = 1;
  g_objects_factory->base.add_ref(&g_objects_factory->base);
  if (!shell->register_scheme_handler_factory(shell, &scheme, &objects,
                                               g_objects_factory)) {
    goto fail;
  }
  g_objects_registered = 1;
  return 1;
fail:
  shim_external_unregister(shell);
  return 0;
}

int shim_external_unregister_checked(cef_request_context_t* shell) {
  cef_string_t scheme, artifacts, objects;
  if((g_artifacts_registered || g_objects_registered) &&
      (!shell || !shell->register_scheme_handler_factory))return 0;
  if (shell != NULL && shell->register_scheme_handler_factory != NULL) {
    external_set_str(&scheme, SHIM_UTF16_LITERAL("https"));
    external_set_str(&artifacts, SHIM_UTF16_LITERAL("gormlin-artifacts"));
    external_set_str(&objects, SHIM_UTF16_LITERAL("gormlin-objects"));
    if (g_artifacts_registered){
      if(!shell->register_scheme_handler_factory(shell, &scheme, &artifacts, NULL))return 0;
      g_artifacts_registered=0;
    }
    if (g_objects_registered){
      if(!shell->register_scheme_handler_factory(shell, &scheme, &objects, NULL))return 0;
      g_objects_registered=0;
    }
  }
  g_artifacts_registered = g_objects_registered = 0;
  if (g_artifacts_factory != NULL) {
    g_artifacts_factory->base.release(&g_artifacts_factory->base);
    g_artifacts_factory = NULL;
  }
  if (g_objects_factory != NULL) {
    g_objects_factory->base.release(&g_objects_factory->base);
    g_objects_factory = NULL;
  }
  return 1;
}
void shim_external_unregister(cef_request_context_t* shell){(void)shim_external_unregister_checked(shell);}
