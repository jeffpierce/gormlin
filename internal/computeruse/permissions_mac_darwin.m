//go:build darwin && cgo

#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#import "permissions_mac.h"

// Gormlin asks at launch for every permission computer use needs, the way other apps do (Jeff,
// 2026-11-10: each one used to be asked only when its first action was tried, and that try failed).
// A granted permission raises nothing. Posting events is covered by Accessibility, so it is asked
// for on its own only when Accessibility is already granted; asking for both would show two
// prompts for the same switch.
int cu_mac_request_permissions(void) {
  @autoreleasepool {
    int granted = 0;
    if (CGPreflightScreenCaptureAccess()) granted |= CU_PERM_SCREEN_RECORDING;
    else CGRequestScreenCaptureAccess();
    if (AXIsProcessTrusted()) {
      granted |= CU_PERM_ACCESSIBILITY;
      if (CGPreflightPostEventAccess()) granted |= CU_PERM_POST_EVENTS;
      else CGRequestPostEventAccess();
    } else {
      NSDictionary *options = @{(id)kAXTrustedCheckOptionPrompt: @YES};
      AXIsProcessTrustedWithOptions((CFDictionaryRef)options);
    }
    if (CGPreflightListenEventAccess()) granted |= CU_PERM_INPUT_MONITORING;
    else CGRequestListenEventAccess();
    return granted;
  }
}
