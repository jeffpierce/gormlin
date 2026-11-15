#ifndef CEF_SHIM_EXTERNAL_H
#define CEF_SHIM_EXTERNAL_H

#include "include/capi/cef_request_context_capi.h"

int shim_external_register(cef_request_context_t* shell);
void shim_external_unregister(cef_request_context_t* shell);
int shim_external_unregister_checked(cef_request_context_t* shell);

extern int goCefExternalLookup(const unsigned short* raw_url, int raw_len,
                              int kind, unsigned char** body, int* body_len,
                              char** mime, char** disposition, int* status);

#endif
