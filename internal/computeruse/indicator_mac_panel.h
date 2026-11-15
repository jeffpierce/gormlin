// Private AppKit panel helpers, included only by indicator_mac_darwin.m.
// Keep these definitions in that translation unit: their state and linkage stay static.
#ifndef GORMLIN_INDICATOR_MAC_PANEL_H
#define GORMLIN_INDICATOR_MAC_PANEL_H

static void cuApplyState(const char *content, const char *detail, const char *accessible) {
  if (cuPanel == nil) return;
  cuContent.stringValue = [NSString stringWithUTF8String:content ?: "Gormlin is using your computer"];
  cuDetail.stringValue = [NSString stringWithUTF8String:detail ?: "Accessibility · No target selected · Stop or Escape"];
  cuHint.stringValue = cuEscapeActive ? @"Escape stops computer use" : @"Use Stop to end computer use. Escape works after Gormlin restarts.";
  cuPanel.accessibilityLabel = [NSString stringWithUTF8String:accessible ?: "Gormlin computer use"];
  cuPanel.accessibilityHelp = cuEscapeActive ? @"Press Escape or activate Stop to release computer use."
                                             : @"Activate Stop to release computer use. Escape works after Gormlin restarts.";
  [cuPanel orderFrontRegardless];
  [cuPanel displayIfNeeded];
}

static const char *cuCreatePanel(const char *content, const char *detail, const char *accessible) {
  if (cuPanel != nil && cuPanel.visible) return "indicator_already_visible";
  NSScreen *screen = NSScreen.mainScreen;
  if (screen == nil) return "indicator_screen_unavailable";
  NSRect visible = screen.visibleFrame;
  CGFloat width = 560, height = 70;
  NSRect frame = NSMakeRect(NSMidX(visible) - width / 2, NSMaxY(visible) - height - 12, width, height);
  cuPanel = [[CUStopPanel alloc] initWithContentRect:frame
      styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
      backing:NSBackingStoreBuffered defer:NO];
  if (cuPanel == nil) return "indicator_window_unavailable";
  cuPanel.level = NSStatusWindowLevel;
  cuPanel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
  cuPanel.hidesOnDeactivate = NO;
  cuPanel.releasedWhenClosed = NO;
  cuPanel.becomesKeyOnlyIfNeeded = YES;
  cuPanel.opaque = YES;
  cuPanel.backgroundColor = [NSColor colorWithCalibratedRed:0.02 green:0.24 blue:0.68 alpha:1.0];
  cuPanel.hasShadow = YES;
  NSView *view = cuPanel.contentView;
  view.wantsLayer = YES;
  view.layer.cornerRadius = 12;
  view.layer.masksToBounds = YES;
  cuContent = [NSTextField labelWithString:@""];
  cuContent.font = [NSFont systemFontOfSize:15 weight:NSFontWeightSemibold];
  cuContent.textColor = NSColor.whiteColor;
  cuDetail = [NSTextField labelWithString:@""];
  cuDetail.font = [NSFont systemFontOfSize:12 weight:NSFontWeightRegular];
  cuDetail.textColor = [NSColor colorWithCalibratedWhite:0.94 alpha:1.0];
  cuHint = [NSTextField labelWithString:@"Escape stops computer use"];
  cuHint.font = [NSFont systemFontOfSize:11 weight:NSFontWeightRegular];
  cuHint.textColor = NSColor.whiteColor;
  NSButton *stop = [NSButton buttonWithTitle:@"Stop" target:cuPanel action:NULL];
  stop.action = @selector(cuComputerUseStop:);
  stop.bezelStyle = NSBezelStyleRounded;
  stop.accessibilityLabel = @"Stop computer use";
  stop.accessibilityHelp = @"Stops computer use and releases held input.";
  [view addSubview:cuContent]; [view addSubview:cuDetail]; [view addSubview:cuHint]; [view addSubview:stop];
  cuContent.frame = NSMakeRect(18, 43, 390, 20);
  cuDetail.frame = NSMakeRect(18, 21, 405, 18);
  cuHint.frame = NSMakeRect(18, 3, 405, 16);
  stop.frame = NSMakeRect(458, 19, 84, 32);
  [stop setAccessibilityElement:YES];
  [cuContent setAccessibilityElement:YES]; [cuDetail setAccessibilityElement:YES]; [cuHint setAccessibilityElement:YES];
  cuApplyState(content, detail, accessible);
  if (!cuPanel.visible) return "indicator_not_visible";
  cuVisible = YES;
  return NULL;
}

static void cuRemovePanel(void) {
  if (cuPanel != nil) {
    [cuPanel orderOut:nil];
    [cuPanel close];
  }
  cuPanel = nil; cuContent = nil; cuDetail = nil; cuHint = nil; cuVisible = NO;
}

#endif
