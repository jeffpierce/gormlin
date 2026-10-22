//go:build darwin

#import <Foundation/Foundation.h>

/* Go owns the process-main loop, so AppKit cannot supply the pool around
 * commands and CefDoMessageLoopWork. Every iteration creates and drains one
 * on that same locked thread, including native callbacks and deferred work.
 * The pool in shim_mac_pump_events covers only that nested AppKit call. */
void* shim_mac_main_pool_create(void) {
  return [[NSAutoreleasePool alloc] init];
}

void shim_mac_main_pool_drain(void* pool) {
  [(NSAutoreleasePool*)pool drain];
}
