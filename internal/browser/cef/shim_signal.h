#ifndef GORMLIN_SHIM_SIGNAL_H
#define GORMLIN_SHIM_SIGNAL_H
/* Chromium installs its own SIGTERM/SIGINT handlers inside cef_initialize,
 * replacing the Go runtime's, so a terminate request killed the process
 * before Go could run the clean shutdown. The bracket captures the handlers
 * Go installed and puts them back; shim_signal_restored reports which ones
 * had been replaced (bit 0 SIGTERM, bit 1 SIGINT) for the start receipt. */
#include <signal.h>
#include <string.h>

static struct sigaction shim_sig_saved[2];
static int shim_sig_restored_mask;

static inline void shim_signal_capture(void) {
  sigaction(SIGTERM, NULL, &shim_sig_saved[0]);
  sigaction(SIGINT, NULL, &shim_sig_saved[1]);
}

static inline void shim_signal_restore(void) {
  static const int sigs[2] = {SIGTERM, SIGINT};
  for (int i = 0; i < 2; i++) {
    struct sigaction now;
    sigaction(sigs[i], NULL, &now);
    if (now.sa_handler != shim_sig_saved[i].sa_handler ||
        ((now.sa_flags ^ shim_sig_saved[i].sa_flags) & SA_SIGINFO)) {
      shim_sig_restored_mask |= 1 << i;
    }
    sigaction(sigs[i], &shim_sig_saved[i], NULL);
  }
}

static inline int shim_signal_restored(void) { return shim_sig_restored_mask; }
#endif
