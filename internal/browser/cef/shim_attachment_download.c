//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_attachment_download.h"
#include "shim_download.h"

int shim_try_start_owned_attachment_download(int handle, cef_browser_t* browser,
                                             const unsigned short* url,
                                             int url_len) {
  cef_browser_host_t* host;
  cef_string_t download_url = {0};
  int owner;
  if (url == NULL || url_len <= 0 ||
      !goCefOwnedObjectDownloadIntent((unsigned short*)url, url_len) ||
      browser == NULL || browser->get_host == NULL)
    return 0;
  int refusal = shim_download_boundary(browser, &owner);
  if (refusal != SHIM_DOWNLOAD_ALLOWED) {
    shim_set_str(&download_url, url, url_len);
    shim_download_report_refusal(refusal, owner, SHIM_DOWNLOAD_ATTACHMENT, NULL, &download_url);
    return 1; /* consumed without either navigation or a download request */
  }
  host = browser->get_host(browser);
  if (host == NULL) return 0;
  if (host->start_download == NULL) {
    host->base.release(&host->base);
    return 0;
  }
  shim_set_str(&download_url, url, url_len);
  host->start_download(host, &download_url);
  host->base.release(&host->base);
  goCefOwnedAttachmentDownloadIssued(handle, url, url_len);
  return 1;
}
