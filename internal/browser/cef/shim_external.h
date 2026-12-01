#ifndef CEF_SHIM_EXTERNAL_H
#define CEF_SHIM_EXTERNAL_H

#include "include/capi/cef_request_context_capi.h"

int shim_external_register(cef_request_context_t* shell);
void shim_external_unregister(cef_request_context_t* shell);
int shim_external_unregister_checked(cef_request_context_t* shell);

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
extern int goCefExternalRead(unsigned long long handle, void* buf, int n);
extern void goCefExternalClose(unsigned long long handle, int reason);

#endif
