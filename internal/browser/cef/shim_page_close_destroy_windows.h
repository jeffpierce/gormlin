#ifndef GORMLIN_SHIM_PAGE_CLOSE_DESTROY_WINDOWS_H
#define GORMLIN_SHIM_PAGE_CLOSE_DESTROY_WINDOWS_H

#define WM_PAGE_CLOSE_DESTROY (WM_APP + 0x51)
#define SHIM_PAGE_CLOSE_ASK_MAX 64

int shim_page_close_destroy_ask(int handle, HWND hwnd);
int shim_page_close_destroy_asked(int handle, uint64_t browser_key);
int shim_page_close_destroy_asked_at(int index, int* handle, uint64_t* browser_key,
    int* close_event);
void shim_page_close_owner_finish(int handle, HWND hwnd, int event, int at_shell_notice);
void shim_page_close_destroy_finish(int handle, uint64_t browser_key, uint64_t window_token,
    HWND hwnd, int event, int at_shell_notice);
void shim_page_close_destroy_retry_asked(int handle, uint64_t browser_key);
void shim_page_close_destroy_retired(int handle, uint64_t browser_key);
void shim_page_close_owner_stay(int handle, uint64_t browser_key);
int shim_page_close_destroy_handle_pending(int handle, uint64_t browser_key);
int shim_page_close_destroy_any(void);
int shim_page_close_destroy_records_any(void);
void shim_page_close_destroy_stay(int handle, uint64_t browser_key);
void shim_page_close_retry_destroy_pending(void);
void shim_page_close_destroy_retry_records(void);
int shim_page_close_destroy_message(HWND sink, UINT message, WPARAM wparam, LPARAM lparam);

#endif
