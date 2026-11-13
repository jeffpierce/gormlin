#ifndef GORMLIN_SHIM_CAPTION_WINDOWS_H
#define GORMLIN_SHIM_CAPTION_WINDOWS_H

/* Read-only observations on the existing owner-thread native dispatch path. */
void shim_caption_regions(int handle, int browser_id, size_t count,
    const cef_draggable_region_t* regions, const cef_rect_t* view_bounds,
    int same_window);
void shim_caption_regions_rejected(int handle, int browser_id, size_t count);
void shim_caption_native_before(HWND hwnd, UINT message, WPARAM wparam,
    LPARAM lparam);
void shim_caption_native_after(HWND hwnd, UINT message, LPARAM lparam,
    LRESULT result);
void shim_caption_client_down(HWND hwnd, LPARAM lparam);
void shim_caption_nonclient_child(const MSG* message);

#endif
