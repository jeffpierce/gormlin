#ifndef CEF_SHIM_DOWNLOAD_H
#define CEF_SHIM_DOWNLOAD_H

#include "include/capi/cef_download_handler_capi.h"

extern void goCefDownloadEvent(int handle, unsigned int download_id,
                               long long received_bytes, long long total_bytes,
                               int state, int interrupt_reason);
void shim_download_install(cef_download_handler_t* handler);

#endif
