#ifndef CEF_SHIM_FETCH_H
#define CEF_SHIM_FETCH_H

/* Event codes of web_fetch's windowless browsers only (shim_fetch_browser.c);
 * these never reach the tab event stream. */
enum {
  SHIM_EV_FETCH_LOADEND = 30,    /* aux = HTTP status code */
  SHIM_EV_FETCH_LOADERROR = 31,  /* aux = cef_errorcode_t */
  SHIM_EV_FETCH_DOWNLOAD = 32,   /* a download was refused */
  SHIM_EV_FETCH_POPUP = 33,      /* a popup was refused */
  SHIM_EV_FETCH_RENDERGONE = 34, /* aux = cef_termination_status_t */
  SHIM_EV_FETCH_CLOSED = 35      /* browser destroyed; handle invalid */
};

/* Windowless, in-memory-context browser for web_fetch (Windows). Returns the
 * handle, or 0 with shim_creation_error() naming the cause. */
int shim_create_fetch_browser(const unsigned short* url, int url_len);
void shim_close_fetch_browser(int handle);

#endif
