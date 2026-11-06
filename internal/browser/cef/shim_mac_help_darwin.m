//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_presentation_mac.h"
#include "shim_views_private.h"

/* The Help menu's one item. It asks the shell page to open its Help view by
 * dispatching `gormlin:open-help` in the shell frame (the same route
 * shim_mac_request_stage_rect uses for gormlin:stage-remeasure); the Help view
 * itself is frontend/src/help, rendering docs/manual. Runs on the AppKit main
 * thread (a menu action). A shell that is not up yet drops the request. */
@interface GormlinHelpTarget : NSObject
- (void)openHelp:(id)sender;
@end

@implementation GormlinHelpTarget
- (void)openHelp:(id)sender {
  (void)sender;
  cef_browser_t* browser = shim_table_get(g_shell_handle);
  cef_frame_t* frame = browser ? browser->get_main_frame(browser) : NULL;
  if (!frame) return;
  NSString* text = @"window.dispatchEvent(new CustomEvent('gormlin:open-help'))";
  unsigned short units[96];
  NSUInteger n = [text length];
  if (n > 96) { frame->base.release(&frame->base); return; }
  [text getCharacters:units range:NSMakeRange(0, n)];
  cef_string_t script = {0}, origin = {0};
  shim_set_str(&script, units, (int)n);
  frame->execute_java_script(frame, &script, &origin, 0);
  frame->base.release(&frame->base);
}
@end

/* Appends the Help menu to the main menu. Called by shim_mac_menu_install before
 * the main menu is set. The key equivalent is the standard Command-? (AppKit
 * applies Shift for the question mark). */
void shim_mac_help_menu_install(NSMenu* main) {
  static GormlinHelpTarget* target;
  if (!target) target = [[GormlinHelpTarget alloc] init];
  NSMenu* help = [[NSMenu alloc] initWithTitle:@"Help"];
  NSMenuItem* open = [help addItemWithTitle:@"Gormlin Help" action:@selector(openHelp:) keyEquivalent:@"?"];
  [open setTarget:target];
  [[main addItemWithTitle:@"Help" action:nil keyEquivalent:@""] setSubmenu:help];
  [NSApp setHelpMenu:help];
#if !__has_feature(objc_arc)
  [help release];
#endif
}
