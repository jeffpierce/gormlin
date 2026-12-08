#ifndef CEF_SHIM_CONTEXT_MENU_API_H
#define CEF_SHIM_CONTEXT_MENU_API_H

/* Plain C menu-effect API; kept out of shim.h's shared declaration list. */
enum { SHIM_CONTEXT_CLIPBOARD_IMAGE = 1, SHIM_CONTEXT_CLIPBOARD_TEXT = 2 };

int shim_context_menu_clipboard(int handle, long long frame_id,
    const unsigned short* operation_id, int operation_len, int action,
    const unsigned short* value, int value_len);
/* A policy refusal already has a typed receipt and a browser notice. */
enum { SHIM_CONTEXT_DOWNLOAD_POLICY_REFUSED = 2 };
int shim_context_menu_start_download(int handle, const unsigned short* url,
                                     int url_len);

enum {
  SHIM_EV_CONTEXT_COPY_IMAGE = 16,
  SHIM_EV_CONTEXT_SAVE_IMAGE = 17,
  SHIM_EV_CONTEXT_COPY_IMAGE_ADDRESS = 18,
  SHIM_EV_CONTEXT_COPY_LINK_ADDRESS = 19,
  SHIM_EV_CONTEXT_CLIPBOARD_RESULT = 20,
  /* Page menu items Gormlin opens in a new tab: target is the page address
   * (View page source) or the whole selected text (Search the web). */
  SHIM_EV_CONTEXT_VIEW_SOURCE = 26,
  SHIM_EV_CONTEXT_SEARCH_SELECTION = 27
};

#endif
