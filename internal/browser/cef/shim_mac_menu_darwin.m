//go:build darwin

#import <AppKit/AppKit.h>
#include "shim_internal.h"

void shim_mac_help_menu_install(NSMenu* main); /* shim_mac_help_darwin.m */

/* AppKit routes Command-key equivalents through the main menu's responder
 * actions. CEF's native browser view handles cut/copy/paste/select-all when
 * those standard actions reach it; without an Edit menu, the mouse context
 * menu works but Command-V has no equivalent to dispatch. */
void shim_mac_menu_install(void) {
  NSMenu* main = [[NSMenu alloc] initWithTitle:@"Gormlin"];
  NSMenu* app = [[NSMenu alloc] initWithTitle:@"Gormlin"];
  NSMenu* services = [[NSMenu alloc] initWithTitle:@"Services"];
  NSMenu* file = [[NSMenu alloc] initWithTitle:@"File"];
  NSMenu* edit = [[NSMenu alloc] initWithTitle:@"Edit"];
  NSMenu* window = [[NSMenu alloc] initWithTitle:@"Window"];

  [[main addItemWithTitle:@"Gormlin" action:nil keyEquivalent:@""] setSubmenu:app];
  [app addItemWithTitle:@"About Gormlin" action:@selector(orderFrontStandardAboutPanel:) keyEquivalent:@""];
  [app addItem:[NSMenuItem separatorItem]];
  [[app addItemWithTitle:@"Services" action:nil keyEquivalent:@""] setSubmenu:services];
  [NSApp setServicesMenu:services];
  [app addItem:[NSMenuItem separatorItem]];
  [app addItemWithTitle:@"Hide Gormlin" action:@selector(hide:) keyEquivalent:@"h"];
  NSMenuItem* hideOthers = [app addItemWithTitle:@"Hide Others"
                                            action:@selector(hideOtherApplications:)
                                     keyEquivalent:@"h"];
  [hideOthers setKeyEquivalentModifierMask:NSEventModifierFlagCommand |
                                         NSEventModifierFlagOption];
  [app addItemWithTitle:@"Show All" action:@selector(unhideAllApplications:)
         keyEquivalent:@""];
  [app addItem:[NSMenuItem separatorItem]];
  [app addItemWithTitle:@"Quit Gormlin" action:@selector(terminate:) keyEquivalent:@"q"];

  [[main addItemWithTitle:@"File" action:nil keyEquivalent:@""] setSubmenu:file];
  [file addItemWithTitle:@"Close Window" action:@selector(performClose:) keyEquivalent:@"w"];

  [[main addItemWithTitle:@"Edit" action:nil keyEquivalent:@""] setSubmenu:edit];
  [edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
  NSMenuItem* redo = [edit addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"z"];
  [redo setKeyEquivalentModifierMask:NSEventModifierFlagCommand | NSEventModifierFlagShift];
  [edit addItem:[NSMenuItem separatorItem]];
  [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
  [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
  [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
  [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];

  [[main addItemWithTitle:@"Window" action:nil keyEquivalent:@""] setSubmenu:window];
  [window addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
  [window addItemWithTitle:@"Zoom" action:@selector(performZoom:) keyEquivalent:@""];
  [NSApp setWindowsMenu:window];
  shim_mac_help_menu_install(main);
  [NSApp setMainMenu:main];
#if !__has_feature(objc_arc)
  [window release];
  [edit release];
  [file release];
  [services release];
  [app release];
  [main release];
#endif
}

