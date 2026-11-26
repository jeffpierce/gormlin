//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_extension_create.h"

#ifndef _WIN32
#include <dlfcn.h>
#endif

/* Custom CEF export, versioned independently of the stock SDK. The callbacks
 * run synchronously on the browser UI thread; strings are borrowed for the call. */
typedef int (*create_page_fn)(const unsigned short*, size_t, const char**);
typedef void (*report_create_fn)(const char*, const char*, int, int, int, int,
                                const char*, const char*, const char*);
typedef int (*install_hooks_fn)(int, create_page_fn, report_create_fn);

extern void goCefExtensionHookStatus(int installed);
extern void goCefExtensionCreated(char* extension, char* api, int handle, int browser,
                                  int tab, int window, int background, char* outcome,
                                  char* cause, char* url);

static int create_page(const unsigned short* path, size_t len, const char** cause) {
#if defined(_WIN32) || defined(__APPLE__)
  cef_request_context_t* context = shim_context_for_kind(SHIM_CONTEXT_CONTENT);
  cef_string_userfree_t cache = context ? context->get_cache_path(context) : NULL;
  int same = cache && len && cache->length == len &&
      memcmp(cache->str, path, len * sizeof(*path)) == 0;
  if (cache) p_cef_string_userfree_utf16_free(cache);
  if (!same) {
    *cause = "profile_is_outside_browser_pane";
    return 0;
  }
  int handle;
#if defined(_WIN32)
  HWND shell = (HWND)(ULONG_PTR)shim_views_window_handle();
  if (!shell || !IsWindow(shell)) {
    *cause = "shell_window_unavailable";
    return 0;
  }
  handle = shim_create_extension_page(shell);
#else
  handle = shim_create_content_view(0, 0, 0, 0, NULL, 0);
#endif
  cef_browser_t* browser = shim_table_get(handle);
  if (!browser) {
    *cause = handle ? "page_browser_not_ready" : shim_creation_error();
    if (handle) shim_close(handle);
    return 0;
  }
  return browser->get_identifier(browser);
#else
  (void)path;
  (void)len;
  *cause = "browser_pane_unavailable_on_platform";
  return 0;
#endif
}

static void report_create(const char* extension, const char* api, int browser,
                          int tab, int window, int background, const char* outcome,
                          const char* cause, const char* url) {
  int handle = browser > 0 ? shim_table_find_by_browser_id(browser) : 0;
  if (strcmp(outcome, "adopted") == 0 && handle == 0) {
    outcome = "refused";
    cause = "page_browser_retired_before_adoption";
  }
  goCefExtensionCreated((char*)extension, (char*)api, handle, browser, tab, window,
                       background, (char*)outcome, (char*)cause, (char*)url);
  if (handle && strcmp(outcome, "refused") == 0) shim_close(handle);
}

void shim_extension_create_install(void* module) {
#ifdef _WIN32
  install_hooks_fn install = (install_hooks_fn)(void*)
      GetProcAddress((HMODULE)module, "cef_gormlin_set_extension_create_hooks");
#else
  install_hooks_fn install = (install_hooks_fn)dlsym(module, "cef_gormlin_set_extension_create_hooks");
#endif
  goCefExtensionHookStatus(install && install(1, create_page, report_create));
}
