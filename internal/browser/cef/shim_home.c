//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_home.h"
#include "shim_external.h"

#include <stdint.h>
#include <wchar.h>

typedef struct {
  cef_resource_handler_t handler;
  unsigned char* body;
  int body_len;
  int offset;
  int status;
  int html;
  int shell;
  char mime[96];
} home_resource_t;

static cef_scheme_handler_factory_t* g_home_factory = NULL;
static cef_scheme_handler_factory_t* g_shell_factory = NULL;
static int g_home_registered = 0;
static int g_shell_registered = 0;

static int g_home_scheme_failed = 0;

static void set_utf16(cef_string_t* out, const unsigned short* value) {
  shim_set_str(out, value, shim_utf16_length(value));
}

/* CEF hands each resource-handler and factory callback its own references
 * (cpptoc); none is kept, so each is released once (gormlin_bugs:591). */
static int CEF_CALLBACK home_open(cef_resource_handler_t* self,
                                  cef_request_t* request,
                                  int* handle_request,
                                  cef_callback_t* callback) {
  (void)self;
  if (request != NULL) request->base.release(&request->base);
  if (callback != NULL) callback->base.release(&callback->base);
  if (handle_request != NULL) *handle_request = 1;
  return 1;
}

static void CEF_CALLBACK home_headers(cef_resource_handler_t* self,
                                      cef_response_t* response,
                                      int64_t* response_length,
                                      cef_string_t* redirect_url) {
  home_resource_t* h = (home_resource_t*)self;
  cef_string_t mime, charset;
  unsigned short mime_units[96];
  int i;
  if (response_length != NULL) *response_length = h->body_len;
  if (redirect_url != NULL) memset(redirect_url, 0, sizeof(*redirect_url));
  if (response == NULL) return;
  response->set_status(response, h->status);
  /* CEF expects a bare MIME type here. The response's charset is set
   * separately below; including "; charset=utf-8" makes Chromium display
   * the HTML document as literal source text. */
  for (i = 0; i < 95 && h->mime[i] != 0 && h->mime[i] != ';'; i++)
    mime_units[i] = (unsigned short)(unsigned char)h->mime[i];
  shim_set_str(&mime, mime_units, i);
  response->set_mime_type(response, &mime);
  if (h->html || strncmp(h->mime, "text/", 5) == 0 ||
      strcmp(h->mime, "application/json") == 0) {
    set_utf16(&charset, SHIM_UTF16_LITERAL("utf-8"));
    response->set_charset(response, &charset);
  }
  response->base.release(&response->base);
}

static int CEF_CALLBACK home_read(cef_resource_handler_t* self, void* data_out,
                                  int bytes_to_read, int* bytes_read,
                                  cef_resource_read_callback_t* callback) {
  home_resource_t* h = (home_resource_t*)self;
  int remaining;
  int count;
  /* Reads finish synchronously; the callback is never kept. */
  if (callback != NULL) callback->base.release(&callback->base);
  if (bytes_read != NULL) *bytes_read = 0;
  if (bytes_read == NULL || data_out == NULL || bytes_to_read <= 0) return 0;
  remaining = h->body_len - h->offset;
  if (remaining <= 0) {
    *bytes_read = 0;
    return 0;
  }
  count = remaining < bytes_to_read ? remaining : bytes_to_read;
  memcpy(data_out, h->body + h->offset, (size_t)count);
  h->offset += count;
  *bytes_read = count;
  return 1;
}

static void CEF_CALLBACK home_cancel(cef_resource_handler_t* self) {
  (void)self;
}

static cef_resource_handler_t* create_home_resource(
    cef_scheme_handler_factory_t* self, cef_browser_t* browser,
    cef_frame_t* frame, const cef_string_t* scheme_name,
    cef_request_t* request, int private_profile) {
  home_resource_t* h;
  unsigned char* body = NULL;
  char* mime = NULL;
  int body_len = 0, status = 0;
  int html;
  int shell = (self == g_shell_factory);
  cef_string_userfree_t raw_url = NULL;
  int ok;
  (void)self;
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
  /* Authenticated favicon bytes are shell UI assets, not general page
   * resources. The factory is registered only on the shell request context;
   * additionally reject unrelated frames/documents within that context. */
  if (shell) {
    const unsigned short* prefix = SHIM_UTF16_LITERAL("gormlin://shell/assets/favicon/");
    int prefix_len = shim_utf16_length(prefix);
    if (raw_url->length >= (size_t)prefix_len &&
        memcmp(raw_url->str, prefix, (size_t)prefix_len * sizeof(unsigned short)) == 0 &&
        (frame == NULL || frame->is_main == NULL || !frame->is_main(frame) ||
         !shim_frame_url_has_prefix(frame, SHELL_URL_PREFIX))) {
      if (p_cef_string_userfree_utf16_free != NULL)
        p_cef_string_userfree_utf16_free((void*)raw_url);
      return NULL;
    }
  }
  if (shell)
    ok = goCefShellLookup((const unsigned short*)raw_url->str,
                          (int)raw_url->length, &body, &body_len, &mime, &status);
  else
    ok = goCefHomeLookup((const unsigned short*)raw_url->str,
                         (int)raw_url->length, private_profile, &body, &body_len, &mime, &status);
  if (p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)raw_url);
  if (!ok || body == NULL || body_len <= 0 || body_len > (4 * 1024 * 1024) ||
      mime == NULL || status < 100 || status > 599) {
    if (body != NULL) free(body);
    if (mime != NULL) free(mime);
    return NULL;
  }
  html = strncmp(mime, "text/html", 9) == 0;
  {
    size_t storage = sizeof(home_resource_t) + (size_t)body_len;
    storage += (sizeof(LONG) - (storage % sizeof(LONG))) % sizeof(LONG);
    h = (home_resource_t*)shim_nav_rc_new(sizeof(cef_resource_handler_t), storage);
  }
  if (h == NULL) {
    free(body);
    free(mime);
    return NULL;
  }
  strncpy(h->mime, mime, sizeof(h->mime) - 1);
  h->mime[sizeof(h->mime) - 1] = 0;
  h->shell = shell;
  free(mime);
  h->body = (unsigned char*)h + sizeof(home_resource_t);
  memcpy(h->body, body, (size_t)body_len);
  free(body);
  h->body_len = body_len;
  h->status = status;
  h->html = html;
  h->handler.open = home_open;
  h->handler.get_response_headers = home_headers;
  h->handler.read = home_read;
  h->handler.cancel = home_cancel;
  return &h->handler;
}

static cef_resource_handler_t* create_and_release(cef_scheme_handler_factory_t* self,
    cef_browser_t* b, cef_frame_t* f, const cef_string_t* scheme, cef_request_t* r, int priv) {
  cef_resource_handler_t* resource = create_home_resource(self, b, f, scheme, r, priv);
  if (r != NULL) r->base.release(&r->base);
  if (f != NULL) f->base.release(&f->base);
  if (b != NULL) b->base.release(&b->base);
  return resource;
}

static cef_resource_handler_t* CEF_CALLBACK home_factory_create(
    cef_scheme_handler_factory_t* self, cef_browser_t* browser,
    cef_frame_t* frame, const cef_string_t* scheme, cef_request_t* request) {
  return create_and_release(self, browser, frame, scheme, request, 0);
}

static cef_resource_handler_t* CEF_CALLBACK private_home_factory_create(
    cef_scheme_handler_factory_t* self, cef_browser_t* browser,
    cef_frame_t* frame, const cef_string_t* scheme, cef_request_t* request) {
  return create_and_release(self, browser, frame, scheme, request, 1);
}

static cef_scheme_handler_factory_t* home_factory_new(void) {
  cef_scheme_handler_factory_t* f =
      (cef_scheme_handler_factory_t*)shim_rc_new(sizeof(*f));
  if (f != NULL) f->create = home_factory_create;
  return f;
}

cef_scheme_handler_factory_t* shim_home_private_factory_new(void) {
  cef_scheme_handler_factory_t* factory = home_factory_new();
  if (factory != NULL) factory->create = private_home_factory_create;
  return factory;
}

void CEF_CALLBACK shim_home_on_register_custom_schemes(
    cef_app_t* self, cef_scheme_registrar_t* registrar) {
  cef_string_t scheme;
  (void)self;
  if (registrar == NULL || registrar->add_custom_scheme == NULL) {
    g_home_scheme_failed = 1;
    return;
  }
  set_utf16(&scheme, SHIM_UTF16_LITERAL("gormlin"));
  if (!registrar->add_custom_scheme(
      registrar, &scheme,
      CEF_SCHEME_OPTION_STANDARD |
          CEF_SCHEME_OPTION_SECURE | CEF_SCHEME_OPTION_CORS_ENABLED |
          CEF_SCHEME_OPTION_FETCH_ENABLED))
    g_home_scheme_failed = 1;
}

int shim_home_scheme_registration_failed(void) { return g_home_scheme_failed; }

cef_scheme_handler_factory_t* shim_home_factory(void) { return g_home_factory; }

int shim_home_register(void) {
  cef_string_t scheme, home_domain, shell_domain;
  cef_request_context_t* content = shim_context_for_kind(SHIM_CONTEXT_CONTENT);
  cef_request_context_t* shell = shim_context_for_kind(SHIM_CONTEXT_SHELL);
  cef_request_context_t* secure = shim_context_for_kind(SHIM_CONTEXT_SECURE);
  if (g_home_registered) return 1;
  if (content == NULL || shell == NULL || secure == NULL || g_home_scheme_failed) return 0;
  g_home_factory = home_factory_new();
  g_shell_factory = home_factory_new();
  if (g_home_factory == NULL || g_shell_factory == NULL) goto fail;
  set_utf16(&scheme, SHIM_UTF16_LITERAL("gormlin"));
  set_utf16(&home_domain, SHIM_UTF16_LITERAL("home"));
  set_utf16(&shell_domain, SHIM_UTF16_LITERAL("shell"));
  g_home_factory->base.add_ref(&g_home_factory->base);
  if (!content->register_scheme_handler_factory(content, &scheme,
                                                &home_domain, g_home_factory)) {
    goto fail;
  }
  g_home_registered = 1;
  if (!shim_home_secure_register()) goto fail;
  g_shell_factory->base.add_ref(&g_shell_factory->base);
  if (!shell->register_scheme_handler_factory(shell, &scheme,
                                               &shell_domain, g_shell_factory)) {
    goto fail;
  }
  g_shell_registered = 1;
  if (!shim_external_register(shell)) goto fail;
  return 1;
fail:
  shim_home_unregister();
  if (g_home_factory != NULL && !g_home_registered) {
    g_home_factory->base.release(&g_home_factory->base);
    g_home_factory = NULL;
  }
  if (g_shell_factory != NULL && !g_shell_registered) {
    g_shell_factory->base.release(&g_shell_factory->base);
    g_shell_factory = NULL;
  }
  return 0;
}

int shim_home_unregister_checked(void) {
  cef_string_t scheme, home_domain, shell_domain;
  cef_request_context_t* content = shim_context_for_kind(SHIM_CONTEXT_CONTENT);
  cef_request_context_t* shell = shim_context_for_kind(SHIM_CONTEXT_SHELL);
  if(!shim_external_unregister_checked(shell))return 0;
  set_utf16(&scheme, SHIM_UTF16_LITERAL("gormlin"));
  set_utf16(&home_domain, SHIM_UTF16_LITERAL("home"));
  set_utf16(&shell_domain, SHIM_UTF16_LITERAL("shell"));
  if(!shim_home_secure_unregister_checked())return 0;
  if (g_home_registered && content != NULL) {
    if(!content->register_scheme_handler_factory(content, &scheme,
                                              &home_domain, NULL))return 0;
    g_home_registered = 0;
    g_home_factory->base.release(&g_home_factory->base);
    g_home_factory = NULL;
  }
  if (g_shell_registered && shell != NULL) {
    if(!shell->register_scheme_handler_factory(shell, &scheme,
                                            &shell_domain, NULL))return 0;
    g_shell_registered = 0;
    g_shell_factory->base.release(&g_shell_factory->base);
    g_shell_factory = NULL;
  }
 return 1;
}

void shim_home_unregister(void){(void)shim_home_unregister_checked();}
