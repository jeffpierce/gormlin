#ifndef CEF_SHIM_DOWNLOAD_H
#define CEF_SHIM_DOWNLOAD_H

#include "include/capi/cef_download_handler_capi.h"

extern void goCefDownloadEvent(int handle, unsigned int download_id,
                               long long received_bytes, long long total_bytes,
                               int state, int interrupt_reason, int cancellable,
                               int paused,
                               unsigned short* name, int name_len,
                               unsigned short* path, int path_len);
int shim_download_control(unsigned int download_id, int op);
void shim_download_install(cef_download_handler_t* handler);

#endif
