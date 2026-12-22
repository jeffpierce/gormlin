#ifndef CEF_SHIM_EXTERNAL_H
#define CEF_SHIM_EXTERNAL_H

#include "include/capi/cef_request_context_capi.h"
#include "include/capi/cef_scheme_capi.h"

int shim_external_register(cef_request_context_t* shell);
void shim_external_unregister(cef_request_context_t* shell);
int shim_external_unregister_checked(cef_request_context_t* shell);
/* shim_external.c: the factories' create callback. shim_external_register.c:
 * 1 for the gormlin-artifacts factory, 2 for gormlin-objects. */
cef_resource_handler_t* CEF_CALLBACK shim_external_create(
    cef_scheme_handler_factory_t* self, cef_browser_t* browser, cef_frame_t* frame,
    const cef_string_t* scheme_name, cef_request_t* request);
int shim_external_factory_kind(cef_scheme_handler_factory_t* factory);

extern int goCefExternalLookup(const unsigned short* raw_url, int raw_len,
                              int kind, unsigned char** body, int* body_len,
                              char** mime, char** disposition, int* status);

/* Content-addressed objects stream: Open answers status and headers and either
 * an inline body or a stream handle; Read drains the handle's byte window. */
extern int goCefExternalOpen(const unsigned short* raw_url, int raw_len,
                             const unsigned short* range, int range_len,
                             unsigned long long* handle, long long* length,
                             unsigned char** body, int* body_len, char** mime,
                             char** disposition, char** content_range,
                             int* status);
/* The same for a local file of a gated page; 0 leaves it to Chromium. */
extern int goCefFileOpen(int browser_id, const unsigned short* raw_url, int raw_len,
                         const unsigned short* range, int range_len,
                         unsigned long long* handle, long long* length,
                         unsigned char** body, int* body_len, char** mime,
                         char** disposition, char** content_range, int* status);
/* Takes over request. NULL when no gate holds the page. */
cef_resource_handler_t* shim_external_file(int browser_id, cef_request_t* request);
extern int goCefExternalRead(unsigned long long handle, void* buf, int n);
extern void goCefExternalClose(unsigned long long handle, int reason);

#endif
