#ifndef CEF_SHIM_ATTACHMENT_DOWNLOAD_H
#define CEF_SHIM_ATTACHMENT_DOWNLOAD_H

extern int goCefOwnedObjectDownloadIntent(unsigned short* raw_url, int raw_len);
extern void goCefOwnedAttachmentDownloadIssued(int handle,
                                                const unsigned short* url,
                                                int url_len);
int shim_try_start_owned_attachment_download(int handle, cef_browser_t* browser,
                                             const unsigned short* url,
                                             int url_len);

#endif
