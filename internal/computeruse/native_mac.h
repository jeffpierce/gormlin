#ifndef GORMLIN_COMPUTER_USE_NATIVE_MAC_H
#define GORMLIN_COMPUTER_USE_NATIVE_MAC_H

#define CU_INPUT_MARKER 0x47524d4c

char *cu_mac_execute_json(const char *request_json);
void cu_mac_free(void *value);

#ifdef __OBJC__
#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>

NSDictionary *cu_mac_windows(void);
NSDictionary *cu_mac_inspect(NSDictionary *request);
NSDictionary *cu_mac_input(NSDictionary *request);
NSDictionary *cu_mac_screenshot(NSDictionary *request);
NSDictionary *cu_mac_ax_action(NSDictionary *request, NSDictionary *window);
NSDictionary *cu_mac_window_for_id(NSString *identifier);
NSDictionary *cu_mac_window_record(NSDictionary *record);
NSString *cu_mac_cause(NSString *cause);
NSDictionary *cu_mac_focus_window(NSDictionary *window);
NSDictionary *cu_mac_window_manage(NSDictionary *request);
AXUIElementRef cu_mac_ax_window(NSDictionary *window, NSString **cause);
id cu_mac_ax_value(AXUIElementRef element, CFStringRef key);
BOOL cu_mac_ax_point(AXUIElementRef element, CGPoint *point);
BOOL cu_mac_ax_size(AXUIElementRef element, CGSize *size);
#endif

#endif
