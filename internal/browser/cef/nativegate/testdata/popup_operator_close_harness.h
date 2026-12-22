static int failed;
#define EXPECT(cond, what) do { if (!(cond)) { printf("FAIL %s\n", what); failed = 1; } } while (0)

static void stay(void) { shim_lifecycle_declined(entry.token, entry.close_attempt); popup.closing = 0; }

int main(void) {
  int frame;
  popup = (popup_t){.key = 5, .browser_id = 9, .opener_handle = 2, .browser = &frame, .frame = &frame};
  entry.token = 5;

  EXPECT(!shim_lifecycle_operator_closing(&entry), "an open popup's navigation is not the operator closing it");
  shim_popup_frame_close_requested(&frame, 1);
  EXPECT(asked_as_operator, "the operator's close asks as the operator's");
  stay();
  EXPECT(!shim_lifecycle_operator_closing(&entry), "after Stay a navigation is not the operator closing it");

  close_popup(&popup, 0);
  EXPECT(!asked_as_operator, "a host's close is not the operator's");
  stay();

  refuse_close = 1;
  shim_popup_frame_close_requested(&frame, 1);
  refuse_close = 0;
  close_popup(&popup, 0);
  EXPECT(!asked_as_operator, "a close that never started leaves no mark");

  if (!failed) printf("ok\n");
  return failed;
}