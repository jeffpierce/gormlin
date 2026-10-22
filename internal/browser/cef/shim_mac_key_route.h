#ifndef GORMLIN_SHIM_MAC_KEY_ROUTE_H
#define GORMLIN_SHIM_MAC_KEY_ROUTE_H

/* macOS Command-shortcut routing. A real Command-Q never reached
 * -[NSApplication sendEvent:] while CEF page content had focus, so Quit is
 * offered at every native stage that can see it, earliest first. Each stage
 * reports to Go (goCefMacKeyRoute, module "browser") so the logs show which
 * stage saw a shortcut and which one acted. Stage numbers are shared with
 * mac_key_route_darwin.go. */
enum {
  SHIM_MAC_KEY_STAGE_LOCAL_MONITOR = 1,
  SHIM_MAC_KEY_STAGE_SEND_EVENT = 2,
  SHIM_MAC_KEY_STAGE_CEF_PRE_KEY = 3,
  SHIM_MAC_KEY_STAGE_PUMP_DEQUEUE = 4
};

/* Installs the local key-down monitor (reason 1 = app init, before CEF).
 * Calling again replaces it so it is the newest monitor (reason 2 = after the
 * CEF window exists). Each install writes an Info receipt. */
void shim_mac_key_route_install(void);
void shim_mac_key_route_reinstall(int reason);

/* CEF keyboard-handler route: key is a Windows virtual key code and modifiers
 * are CEF EVENTFLAG_* bits. Reports and, for Command-Q, requests the ordered
 * quit. Returns 1 when the event was a quit and was acted on. */
int shim_mac_key_route_cef_quit(int windows_key_code, unsigned int cef_modifiers);

#ifdef __OBJC__
#import <AppKit/AppKit.h>
BOOL shim_mac_key_is_quit(NSEvent* event);
/* Reports a key-down seen at stage. Command shortcuts report their letter;
 * plain keys report only that a key-down passed (never which key), as the
 * positive control that the stage sees keyboard input at all. */
void shim_mac_key_route_report(NSEvent* event, int stage, int handled);
#endif

#endif
