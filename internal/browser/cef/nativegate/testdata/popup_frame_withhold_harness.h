static int failed;
#define EXPECT(cond, what) do { if (!(cond)) { printf("FAIL %s\n", what); failed = 1; } } while (0)

static int titled(HWND frame, const wchar_t* want) {
  wchar_t got[256];
  GetWindowTextW(frame, got, 256);
  return !wcscmp(got, want);
}
static int page_visible(HWND child) { return (GetWindowLongPtrW(child, GWL_STYLE) & WS_VISIBLE) != 0; }

int main(void) {
  popup_frame_data_t data = {.pending_index = -1, .opener_handle = 2, .browser_id = 9, .profile = 1};
  WNDCLASSW wc = {.lpfnWndProc = frame_proc, .cbWndExtra = sizeof(void*), .hInstance = GetModuleHandleW(NULL), .lpszClassName = L"GormlinPopupFrameTest"};
  RegisterClassW(&wc);
  HWND frame = CreateWindowExW(0, wc.lpszClassName, L"", WS_OVERLAPPEDWINDOW, 0, 0, 100, 100, NULL, NULL, wc.hInstance, &data);
  HWND child = CreateWindowExW(0, L"STATIC", L"", WS_CHILD | WS_VISIBLE, 0, 0, 10, 10, frame, NULL, wc.hInstance, NULL);
  cef_string_t bank = {L"Bank", 4}, later = {L"Bank 2", 6};

  shim_popup_frame_title(frame, &bank);
  is_protected = 1;
  SendMessageW(frame, WM_SHOWWINDOW, TRUE, 0);
  EXPECT(page_visible(child) && titled(frame, L"Bank"), "a protected popup shows its page and title");

  is_protected = 0;
  SendMessageW(frame, WM_SHOWWINDOW, TRUE, 0);
  EXPECT(lost_calls == 1 && !page_visible(child), "the page is hidden");
  EXPECT(titled(frame, L"Secure popup"), "the title is hidden");
  shim_popup_frame_title(frame, &later);
  SendMessageW(frame, WM_SHOWWINDOW, TRUE, 0);
  EXPECT(lost_calls == 2 && !page_visible(child) && titled(frame, L"Secure popup"), "still hidden while not protected");
  SendMessageW(frame, WM_CLOSE, 0, 0);
  EXPECT(close_requests == 1, "X still asks to close it");

  is_protected = 1;
  SendMessageW(frame, WM_SHOWWINDOW, TRUE, 0);
  EXPECT(page_visible(child) && titled(frame, L"Bank 2"), "protected again: the page and its title are back");
  DestroyWindow(frame);
  if (!failed) printf("ok\n");
  return failed;
}
