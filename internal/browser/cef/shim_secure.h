#ifndef CEF_SHIM_SECURE_H
#define CEF_SHIM_SECURE_H

/* Secure-tab decisions that leave the shim for Go (secure_events.go). */

/* 1: allowed. popup: the navigating browser is a popup frame its owner opened. */
extern int goCefSecureNavigationAllowed(int handle, int popup, unsigned short* url,
                                        int url_len, int truncated);
/* stage: 1 can_download, 2 on_before_download, 3 on_download_updated. */
extern void goCefSecureDownloadRefused(int handle, int stage, unsigned short* url, int url_len);

/* A secure tab's popup frame was (applied) or could not be excluded from capture. */
extern void goCefSecurePopupCapture(int opener_handle, int popup_id, int applied,
                                    unsigned int win32_error);

/* shim_secure_nav.c */
int shim_secure_navigation_refused(int handle, int browser_id,
                                   const unsigned short* url, int url_len, int truncated);

#endif
