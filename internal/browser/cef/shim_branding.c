//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "include/cef_version.h"
#include <stdio.h>

extern int goCefBrandBuildVersion(char* dest, int capacity);
extern void goCefBrandProduct(char* value);

/* CEF borrows the string for the process lifetime (cef_types.h
 * user_agent_product), so it lives in static storage. */
static char product[192];
static unsigned short product_units[192];

/* user_agent_product replaces the product portion of Chromium's own
 * User-Agent: "... (KHTML, like Gecko) <product> Safari/537.36". Keeping
 * Chrome/<major>.0.0.0 first preserves Chromium's reduced-UA shape; the
 * Gormlin token follows it the way other Chromium browsers add theirs.
 * Client hints keep Chromium's own brand list. */
void shim_branding_settings(cef_settings_t* settings) {
  char build[128];
  int n;
  product[0] = 0;
  if (!goCefBrandBuildVersion(build, sizeof(build))) return;
  n = snprintf(product, sizeof(product), "Chrome/%d.0.0.0 Gormlin/%s",
               CHROME_VERSION_MAJOR, build);
  if (n <= 0 || n >= (int)sizeof(product)) {
    product[0] = 0;
    return;
  }
  for (int i = 0; i < n; i++)
    product_units[i] = (unsigned short)(unsigned char)product[i];
  product_units[n] = 0;
  shim_set_str(&settings->user_agent_product, product_units, n);
}

void shim_branding_started(void) {
  if (product[0]) goCefBrandProduct(product);
}
