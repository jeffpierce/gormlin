//go:build darwin && cgo

#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

/* The display name of the application Launch Services opens scheme with, without
 * a trailing ".app". NULL when no application is registered. The caller frees it. */
char* gormlin_applink_handler(const char* scheme) {
  @autoreleasepool {
    NSURL* probe = [NSURL URLWithString:[NSString stringWithFormat:@"%s:", scheme]];
    if (probe == nil) return NULL;
    NSURL* app = [[NSWorkspace sharedWorkspace] URLForApplicationToOpenURL:probe];
    if (app == nil) return NULL;
    NSString* name = [[NSFileManager defaultManager] displayNameAtPath:[app path]];
    if (name == nil) return NULL;
    if ([name hasSuffix:@".app"]) name = [name substringToIndex:[name length] - 4];
    return strdup([name UTF8String]);
  }
}

/* Returns 1 when the system accepted the URL, 0 when it is not a valid URL or the
 * system refused it. */
int gormlin_applink_open(const char* url) {
  @autoreleasepool {
    NSURL* target = [NSURL URLWithString:@(url)];
    if (target == nil) return 0;
    return [[NSWorkspace sharedWorkspace] openURL:target] ? 1 : 0;
  }
}
