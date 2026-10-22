//go:build darwin

#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include "shim_presentation_mac.h"

/* An associated receipt owns no reference to the CEF view. Its destruction
 * observes that exact view's lifetime without replacing CEF's class/dealloc.
 * CEF's own dealloc triggers WindowDestroyed; BeforeClose remains authority
 * for handle retirement. This receipt cannot manufacture that acknowledgement. */
@interface GormlinContentLifetime : NSObject {
  int handle_, browser_id_;
  uint64_t incarnation_;
}
- (id)initWithRecord:(shim_mac_content_t*)record;
@end

@implementation GormlinContentLifetime
- (id)initWithRecord:(shim_mac_content_t*)record {
  if ((self = [super init])) {
    handle_ = record->handle;
    browser_id_ = record->browser_id;
    incarnation_ = record->incarnation;
  }
  return self;
}
- (void)dealloc {
  shim_mac_content_t* live = shim_mac_content_get(handle_);
  if (live && live->browser_id == browser_id_ && live->incarnation == incarnation_)
    live->page = NULL;
  NSLog(@"[gormlin browser] content_native_view_destroyed handle=%d browser_id=%d incarnation=%llu",
        handle_, browser_id_, (unsigned long long)incarnation_);
  [super dealloc];
}
@end

void shim_mac_content_observe_lifetime(shim_mac_content_t* record) {
  static char lifetime_key;
  if (!record || !record->page || ![NSThread isMainThread]) return;
  NSView* page = (NSView*)record->page;
  GormlinContentLifetime* receipt = [[GormlinContentLifetime alloc] initWithRecord:record];
  objc_setAssociatedObject(page, &lifetime_key, receipt, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
  [receipt release];
  NSLog(@"[gormlin browser] content_native_view_observed handle=%d browser_id=%d incarnation=%llu class=%@ parent_matches=%d",
        record->handle, record->browser_id, (unsigned long long)record->incarnation,
        NSStringFromClass([page class]), [page superview] == (NSView*)record->container);
}
