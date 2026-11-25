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

/* Chromium also installs handlers of its own inside cef_initialize (on Linux
 * SIGCHLD and SIGHUP) without SA_ONSTACK. The kernel then builds the signal
 * frame on whatever stack the receiving thread is on; on a Go thread that is
 * a goroutine stack, which can be 2 KB, while the frame is ~3 KB on a CPU with
 * AVX-512 state. The frame overwrites the stack below it (another goroutine's
 * frames or the stack pool's free list), and the GC later dies with "traceback
 * did not unwind completely" or a fault in stackalloc. Go requires SA_ONSTACK
 * on every non-Go handler (os/signal docs); with it the frame lands on the
 * thread's signal stack (Go's 32 KB gsignal stack on Go threads). This keeps
 * each handler and only adds the flag; shim_signal_onstack_added reports
 * which signals needed it (bit n-1 = signal n) for the start receipt. */
static unsigned long long shim_sig_onstack_mask;

static inline void shim_signal_onstack(void) {
  for (int sig = 1; sig < 65; sig++) {
    struct sigaction now;
    if (sigaction(sig, NULL, &now) != 0) continue;
    void* handler = (now.sa_flags & SA_SIGINFO) ? (void*)now.sa_sigaction
                                                : (void*)now.sa_handler;
    if (handler == (void*)SIG_DFL || handler == (void*)SIG_IGN) continue;
    if (now.sa_flags & SA_ONSTACK) continue;
    now.sa_flags |= SA_ONSTACK;
    if (sigaction(sig, &now, NULL) == 0) shim_sig_onstack_mask |= 1ULL << (sig - 1);
  }
}

static inline unsigned long long shim_signal_onstack_added(void) {
  return shim_sig_onstack_mask;
}
#endif
