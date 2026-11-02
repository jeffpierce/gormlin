
#import <AppKit/AppKit.h>

/* Go exports (tray_darwin.go). The text argument is borrowed for the call. */
extern void goShellMacTrayAdded(int ok);
extern void goShellMacTrayQuit(void);

static NSStatusItem* g_tray_item = nil;
static NSMenuItem* g_tray_status = nil;
static id g_tray_target = nil;

@interface GormlinTrayTarget : NSObject
- (void)show:(id)sender;
- (void)quit:(id)sender;
@end

@implementation GormlinTrayTarget
/* Same as the Windows tray: bring the window back from minimize or hide. */
- (void)show:(id)sender {
  (void)sender;
  [NSApp unhide:nil];
  [NSApp activateIgnoringOtherApps:YES];
  for (NSWindow* window in [NSApp windows]) {
    if ([window isMiniaturized]) [window deminiaturize:nil];
    if ([window canBecomeMainWindow]) [window makeKeyAndOrderFront:nil];
  }
}
- (void)quit:(id)sender {
  (void)sender;
  goShellMacTrayQuit();
}
@end

/* AppKit objects are created and changed on the main thread; the Gormlin main
 * loop runs the main run loop every pump tick, which drains this queue. */
void gormlin_shell_mac_tray_add(const char* text) {
  NSString* title = [NSString stringWithUTF8String:text];
  dispatch_async(dispatch_get_main_queue(), ^{
    @autoreleasepool {
      NSImage* icon = [[NSApp applicationIconImage] copy];
      if (NSApp == nil || title == nil || icon == nil) {
        [icon release];
        goShellMacTrayAdded(0);
        return;
      }
      [icon setSize:NSMakeSize(18, 18)];
      g_tray_target = [[GormlinTrayTarget alloc] init];
      /* This file is built without ARC, like every Gormlin .m file, and
       * NSStatusBar does not retain the item it returns: the global holds the
       * one reference, or the item is freed when this pool drains and the next
       * set_text messages a dead object (crash on boot, 2026-11-02). */
      g_tray_item = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength] retain];
      [[g_tray_item button] setImage:icon];
      [icon release];
      [[g_tray_item button] setToolTip:title];
      NSMenu* menu = [[NSMenu alloc] initWithTitle:@"Gormlin"];
      NSMenuItem* show = [menu addItemWithTitle:@"Show Gormlin" action:@selector(show:) keyEquivalent:@""];
      [show setTarget:g_tray_target];
      g_tray_status = [menu addItemWithTitle:title action:nil keyEquivalent:@""];
      [g_tray_status setEnabled:NO];
      [menu addItem:[NSMenuItem separatorItem]];
      NSMenuItem* quit = [menu addItemWithTitle:@"Quit Gormlin" action:@selector(quit:) keyEquivalent:@""];
      [quit setTarget:g_tray_target];
      [g_tray_item setMenu:menu];
      [menu release];
      goShellMacTrayAdded(1);
    }
  });
}

void gormlin_shell_mac_tray_set_text(const char* text) {
  NSString* title = [NSString stringWithUTF8String:text];
  if (title == nil) return;
  dispatch_async(dispatch_get_main_queue(), ^{
    if (g_tray_item == nil) return;
    [[g_tray_item button] setToolTip:title];
    [g_tray_status setTitle:title];
  });
}

void gormlin_shell_mac_tray_remove(void) {
  dispatch_async(dispatch_get_main_queue(), ^{
    if (g_tray_item == nil) return;
    [[NSStatusBar systemStatusBar] removeStatusItem:g_tray_item];
    [g_tray_item release];
    [g_tray_target release];
    g_tray_item = nil;
    g_tray_status = nil;
    g_tray_target = nil;
  });
}
