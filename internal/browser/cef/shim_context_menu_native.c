//go:build windows

#include "shim_internal.h"
#include "shim_context_menu_native.h"
#include "shim_context_menu_font.h"

#include <wchar.h>

#define MENU_MAX_ITEMS 48

/* sRGB conversion of the accepted C2 tokens in frontend/src/tokens/design.css:
 * shell-menu, shell-menu-border, shell-menu-selected. Text is the AAA
 * emphasis/primary/secondary tiers from tokens/colors.css. */
#define TOKEN_MENU RGB(21, 23, 27)
#define TOKEN_BORDER RGB(50, 56, 67)
#define TOKEN_SELECTED RGB(30, 37, 63)
#define TOKEN_TEXT RGB(199, 203, 209)
#define TOKEN_TEXT_SELECTED RGB(235, 239, 245)
#define TOKEN_DISABLED RGB(180, 184, 190)

typedef UINT (WINAPI* get_dpi_for_window_t)(HWND);

typedef struct {
  int command;
  int enabled;
  int separator;
  wchar_t label[128];
} styled_item_t;

typedef struct {
  HWND owner;
  WNDPROC previous;
  HFONT font;
  HBRUSH background;
  UINT dpi;
  int high_contrast;
  int draw_calls;
  COLORREF drawn_background;
  styled_item_t items[MENU_MAX_ITEMS];
  int count;
} styled_popup_t;

static styled_popup_t* g_popup = NULL;

static int scale_dip(int dip, UINT dpi) {
  return MulDiv(dip, dpi > 0 ? dpi : 96, 96);
}

static UINT popup_dpi(HWND window) {
  HMODULE user32 = GetModuleHandleW(L"user32.dll");
  get_dpi_for_window_t get_dpi = user32 == NULL ? NULL :
      (get_dpi_for_window_t)GetProcAddress(user32, "GetDpiForWindow");
  UINT dpi = get_dpi == NULL ? 96 : get_dpi(window);
  return dpi == 0 ? 96 : dpi;
}

static int forced_colors(void) {
  HIGHCONTRASTW contrast;
  memset(&contrast, 0, sizeof(contrast));
  contrast.cbSize = sizeof(contrast);
  return SystemParametersInfoW(SPI_GETHIGHCONTRAST, sizeof(contrast),
                               &contrast, 0) &&
         (contrast.dwFlags & HCF_HIGHCONTRASTON) != 0;
}

static COLORREF popup_color(styled_popup_t* popup, int kind) {
  if (popup->high_contrast) {
    switch (kind) {
      case 0: return GetSysColor(COLOR_MENU);
      case 1: return GetSysColor(COLOR_MENUTEXT);
      case 2: return GetSysColor(COLOR_HIGHLIGHT);
      case 3: return GetSysColor(COLOR_HIGHLIGHTTEXT);
      case 4: return GetSysColor(COLOR_GRAYTEXT);
      default: return GetSysColor(COLOR_3DSHADOW);
    }
  }
  switch (kind) {
    case 0: return TOKEN_MENU;
    case 1: return TOKEN_TEXT;
    case 2: return TOKEN_SELECTED;
    case 3: return TOKEN_TEXT_SELECTED;
    case 4: return TOKEN_DISABLED;
    default: return TOKEN_BORDER;
  }
}

static void draw_item(styled_popup_t* popup, DRAWITEMSTRUCT* draw) {
  styled_item_t* item = (styled_item_t*)draw->itemData;
  if (item == NULL) return;
  RECT rect = draw->rcItem;
  int selected = (draw->itemState & ODS_SELECTED) != 0 && item->enabled;
  HBRUSH base = CreateSolidBrush(popup_color(popup, 0));
  FillRect(draw->hDC, &rect, base);
  popup->draw_calls++;
  popup->drawn_background = GetPixel(draw->hDC, rect.left + 1, rect.top + 1);
  DeleteObject(base);
  if (item->separator) {
    RECT rule = {rect.left + scale_dip(12, popup->dpi),
                 (rect.top + rect.bottom) / 2,
                 rect.right - scale_dip(12, popup->dpi),
                 (rect.top + rect.bottom) / 2 + scale_dip(1, popup->dpi)};
    HBRUSH border = CreateSolidBrush(popup_color(popup, 5));
    FillRect(draw->hDC, &rule, border);
    DeleteObject(border);
    return;
  }
  if (selected) {
    RECT highlight = rect;
    InflateRect(&highlight, -scale_dip(5, popup->dpi), -scale_dip(2, popup->dpi));
    HBRUSH chosen = CreateSolidBrush(popup_color(popup, 2));
    FillRect(draw->hDC, &highlight, chosen);
    DeleteObject(chosen);
  }
  rect.left += scale_dip(15, popup->dpi);
  rect.right -= scale_dip(10, popup->dpi);
  SetBkMode(draw->hDC, TRANSPARENT);
  SetTextColor(draw->hDC, popup_color(popup,
               item->enabled ? (selected ? 3 : 1) : 4));
  HFONT prior = (HFONT)SelectObject(draw->hDC, popup->font);
  DrawTextW(draw->hDC, item->label, -1, &rect,
            DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS | DT_NOPREFIX);
  SelectObject(draw->hDC, prior);
}

static LRESULT CALLBACK styled_owner_proc(HWND window, UINT message,
                                           WPARAM wparam, LPARAM lparam) {
  styled_popup_t* popup = g_popup;
  if (popup != NULL && popup->owner == window) {
    if (message == WM_MEASUREITEM && wparam == 0) {
      MEASUREITEMSTRUCT* item = (MEASUREITEMSTRUCT*)lparam;
      styled_item_t* data = (styled_item_t*)item->itemData;
      if (data == NULL) return FALSE;
      item->itemWidth = scale_dip(234, popup->dpi);
      item->itemHeight = scale_dip(data->separator ? 9 : 44, popup->dpi);
      return TRUE;
    }
    if (message == WM_DRAWITEM && wparam == 0) {
      draw_item(popup, (DRAWITEMSTRUCT*)lparam);
      return TRUE;
    }
  }
  return popup != NULL && popup->previous != NULL
      ? CallWindowProcW(popup->previous, window, message, wparam, lparam)
      : DefWindowProcW(window, message, wparam, lparam);
}

static int copy_model(styled_popup_t* popup, cef_menu_model_t* model) {
  size_t n;
  if (model == NULL || model->get_count == NULL ||
      model->get_command_id_at == NULL || model->get_type_at == NULL ||
      model->get_label_at == NULL || model->is_enabled_at == NULL) return 0;
  n = model->get_count(model);
  if (n == 0 || n > MENU_MAX_ITEMS) return 0;
  for (size_t i = 0; i < n; ++i) {
    styled_item_t* item = &popup->items[i];
    cef_menu_item_type_t type = model->get_type_at(model, i);
    if (type == MENUITEMTYPE_SUBMENU) return 0;
    cef_string_userfree_t name = model->get_label_at(model, i);
    size_t length = name == NULL ? 0 : name->length;
    if (length > 127) length = 127;
    if (length > 0) memcpy(item->label, name->str, length * sizeof(wchar_t));
    item->label[length] = 0;
    if (name != NULL && p_cef_string_userfree_utf16_free != NULL)
      p_cef_string_userfree_utf16_free((void*)name);
    item->command = model->get_command_id_at(model, i);
    item->separator = type == MENUITEMTYPE_SEPARATOR;
    item->enabled = !item->separator && model->is_enabled_at(model, i) != 0;
  }
  popup->count = (int)n;
  return 1;
}

static int fill_menu(HMENU menu, styled_popup_t* popup) {
  MENUINFO info;
  memset(&info, 0, sizeof(info));
  info.cbSize = sizeof(info);
  info.fMask = MIM_BACKGROUND | MIM_STYLE;
  info.hbrBack = popup->background;
  info.dwStyle = MNS_NOCHECK;
  if (!SetMenuInfo(menu, &info)) return 0;
  for (int i = 0; i < popup->count; ++i) {
    styled_item_t* item = &popup->items[i];
    MENUITEMINFOW native;
    memset(&native, 0, sizeof(native));
    native.cbSize = sizeof(native);
    native.fMask = MIIM_FTYPE | MIIM_ID | MIIM_STATE | MIIM_DATA | MIIM_STRING;
    native.fType = MFT_OWNERDRAW;
    native.wID = item->command;
    native.fState = item->enabled ? MFS_ENABLED : MFS_DISABLED;
    native.dwItemData = (ULONG_PTR)item;
    native.dwTypeData = item->label;
    native.cch = (UINT)wcslen(item->label);
    if (!InsertMenuItemW(menu, (UINT)i, TRUE, &native)) return 0;
    /* MIIM_STRING is needed for accessibility; some Windows menu paths reset
     * fType when setting the string and silently bypass WM_DRAWITEM. */
    native.fMask = MIIM_FTYPE;
    if (!GetMenuItemInfoW(menu, (UINT)i, TRUE, &native)) return 0;
    if ((native.fType & MFT_OWNERDRAW) == 0) {
      native.fType |= MFT_OWNERDRAW;
      if (!SetMenuItemInfoW(menu, (UINT)i, TRUE, &native)) return 0;
    }
  }
  return 1;
}

int shim_context_menu_styled(cef_browser_t* browser,
                             cef_context_menu_params_t* params,
                             cef_menu_model_t* model,
                             styled_menu_receipt_t* receipt) {
  cef_browser_host_t* host;
  HWND child;
  HMENU menu;
  styled_popup_t popup;
  POINT point;
  LONG_PTR previous;
  int result = 0;
  if (receipt == NULL) return 0;
  memset(receipt, 0, sizeof(*receipt));
  receipt->drawn_background = CLR_INVALID;
  if (browser == NULL || browser->get_host == NULL || g_popup != NULL) {
    receipt->fallback = 1;
    return 0;
  }
  host = browser->get_host(browser);
  if (host == NULL || host->get_window_handle == NULL) {
    if (host != NULL) host->base.release(&host->base);
    receipt->fallback = 2;
    return 0;
  }
  child = (HWND)host->get_window_handle(host);
  host->base.release(&host->base);
  if (child == NULL || !IsWindow(child) ||
      GetWindowThreadProcessId(child, NULL) != GetCurrentThreadId()) {
    receipt->fallback = 3;
    return 0;
  }
  memset(&popup, 0, sizeof(popup));
  popup.owner = child;
  popup.dpi = popup_dpi(child);
  popup.high_contrast = forced_colors();
  receipt->dpi = (int)popup.dpi;
  receipt->high_contrast = popup.high_contrast;
  receipt->requested_background = popup_color(&popup, 0);
  if (!copy_model(&popup, model)) { receipt->fallback = 4; return 0; }
  shim_menu_ensure_font();
  receipt->font_status = shim_menu_font_status(&receipt->font_error);
  popup.font = CreateFontW(-scale_dip(13, popup.dpi), 0, 0, 0, FW_NORMAL,
                           FALSE, FALSE, FALSE, DEFAULT_CHARSET,
                           OUT_DEFAULT_PRECIS, CLIP_DEFAULT_PRECIS,
                           CLEARTYPE_QUALITY, DEFAULT_PITCH, L"Inter");
  popup.background = CreateSolidBrush(popup_color(&popup, 0));
  menu = CreatePopupMenu();
  if (popup.font == NULL || popup.background == NULL || menu == NULL) {
    receipt->fallback = 5; goto done;
  }
  if (!fill_menu(menu, &popup)) { receipt->fallback = 6; goto done; }
  SetLastError(0);
  previous = SetWindowLongPtrW(child, GWLP_WNDPROC, (LONG_PTR)styled_owner_proc);
  if (previous == 0 && GetLastError() != 0) {
    receipt->fallback = 7; goto done;
  }
  popup.previous = (WNDPROC)previous;
  g_popup = &popup;
  point.x = params != NULL && params->get_xcoord != NULL ?
      params->get_xcoord(params) : -1;
  point.y = params != NULL && params->get_ycoord != NULL ?
      params->get_ycoord(params) : -1;
  if (point.x < 0 || point.y < 0) {
    RECT client;
    if (!GetClientRect(child, &client)) { receipt->fallback = 8; goto restore; }
    point.x = (client.left + client.right) / 2;
    point.y = (client.top + client.bottom) / 2;
  }
  if (!ClientToScreen(child, &point)) { receipt->fallback = 9; goto restore; }
  SetForegroundWindow(GetAncestor(child, GA_ROOT));
  receipt->selected = (int)TrackPopupMenuEx(menu,
      TPM_LEFTALIGN | TPM_TOPALIGN | TPM_RIGHTBUTTON | TPM_RETURNCMD |
      TPM_NONOTIFY, point.x, point.y, child, NULL);
  PostMessageW(child, WM_NULL, 0, 0);
  result = 1;
restore:
  receipt->draw_calls = popup.draw_calls;
  receipt->drawn_background = popup.drawn_background;
  if (IsWindow(child)) SetWindowLongPtrW(child, GWLP_WNDPROC, previous);
  g_popup = NULL;
done:
  if (menu != NULL) DestroyMenu(menu);
  if (popup.background != NULL) DeleteObject(popup.background);
  if (popup.font != NULL) DeleteObject(popup.font);
  return result;
}
