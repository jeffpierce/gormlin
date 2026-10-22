//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <UserNotifications/UserNotifications.h>
#include <stdlib.h>

/* Go exports (mac_native_darwin.go). String arguments are borrowed for the
 * duration of the call; Go copies them before returning. */
extern void goAlertsMacSettings(int authorization, int alert, int badge, int style, int center);
extern void goAlertsMacAuthorization(int granted, long code, char* text);
extern void goAlertsMacPosted(int requestID, long code, char* text);
extern void goAlertsMacActivated(char* activation);
extern void goAlertsMacBadgeApplied(int sequence, int applied);

static NSString* const kGormlinActivationKey = @"gormlin_activation";

/* UNUserNotificationCenter raises (and kills the process) when the main bundle
 * is not an app bundle, e.g. a bare executable run from a build directory. */
int gormlin_alerts_mac_bundled(void) {
  @autoreleasepool {
    NSBundle* bundle = [NSBundle mainBundle];
    NSString* identifier = [bundle bundleIdentifier];
    NSString* path = [bundle bundlePath];
    return (identifier != nil && [identifier length] > 0 && path != nil &&
            [path hasSuffix:@".app"]) ? 1 : 0;
  }
}

int gormlin_alerts_mac_has_app(void) { return NSApp != nil ? 1 : 0; }

static char* gormlinErrorText(NSError* error) {
  if (error == nil) return NULL;
  NSString* text = [error localizedDescription];
  return text != nil ? (char*)[text UTF8String] : NULL;
}

@interface GormlinAlertsNotificationDelegate : NSObject <UNUserNotificationCenterDelegate>
@end

@implementation GormlinAlertsNotificationDelegate
/* Windows shows a toast whether or not Gormlin is focused; do the same. */
- (void)userNotificationCenter:(UNUserNotificationCenter*)center
       willPresentNotification:(UNNotification*)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))completionHandler {
  (void)center;
  (void)notification;
  completionHandler(UNNotificationPresentationOptionBanner |
                    UNNotificationPresentationOptionList |
                    UNNotificationPresentationOptionSound);
}

/* A click hands back the exact event identity the notice was posted with. */
- (void)userNotificationCenter:(UNUserNotificationCenter*)center
    didReceiveNotificationResponse:(UNNotificationResponse*)response
             withCompletionHandler:(void (^)(void))completionHandler {
  (void)center;
  if ([[response actionIdentifier] isEqualToString:UNNotificationDefaultActionIdentifier]) {
    id value = [[[[response notification] request] content] userInfo][kGormlinActivationKey];
    if ([value isKindOfClass:[NSString class]])
      goAlertsMacActivated((char*)[(NSString*)value UTF8String]);
  }
  completionHandler();
}
@end

static GormlinAlertsNotificationDelegate* g_alerts_delegate = nil;

static void gormlinReadSettings(void) {
  [[UNUserNotificationCenter currentNotificationCenter]
      getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings* settings) {
        if (settings == nil) {
          goAlertsMacSettings(-1, 0, 0, 0, 0);
          return;
        }
        goAlertsMacSettings((int)[settings authorizationStatus], (int)[settings alertSetting],
                            (int)[settings badgeSetting], (int)[settings alertStyle],
                            (int)[settings notificationCenterSetting]);
      }];
}

/* macOS delivers the click that cold-launched Gormlin only to a delegate set
 * before NSApp finishes launching, so the main thread calls this right after
 * NSApp exists (cef.OnMacApplicationCreated). The delegate is retained for the
 * process lifetime because the center holds its delegate weakly. Returns 1
 * when the delegate is in place. */
int gormlin_alerts_mac_install_delegate(void) {
  @autoreleasepool {
    if (!gormlin_alerts_mac_bundled()) return 0;
    if (g_alerts_delegate == nil) {
      g_alerts_delegate = [[GormlinAlertsNotificationDelegate alloc] init];
      [[UNUserNotificationCenter currentNotificationCenter] setDelegate:g_alerts_delegate];
    }
    return 1;
  }
}

/* Called once. The authorization request shows macOS's permission prompt the
 * first time only; later calls just report the answer. */
void gormlin_alerts_mac_start(void) {
  @autoreleasepool {
    if (!gormlin_alerts_mac_install_delegate()) return;
    UNUserNotificationCenter* center = [UNUserNotificationCenter currentNotificationCenter];
    UNAuthorizationOptions options = UNAuthorizationOptionAlert |
                                     UNAuthorizationOptionSound |
                                     UNAuthorizationOptionBadge;
    [center requestAuthorizationWithOptions:options
                          completionHandler:^(BOOL granted, NSError* error) {
                            goAlertsMacAuthorization(granted ? 1 : 0,
                                                     error != nil ? (long)[error code] : 0,
                                                     gormlinErrorText(error));
                            gormlinReadSettings();
                          }];
    /* The completion above waits for the operator's answer on first run;
     * report "not determined" now so nothing is sent into a pending prompt. */
    gormlinReadSettings();
  }
}

void gormlin_alerts_mac_refresh(void) {
  @autoreleasepool {
    if (!gormlin_alerts_mac_bundled()) return;
    gormlinReadSettings();
  }
}

/* Returns 1 when the request was handed to the notification center; the
 * outcome arrives through goAlertsMacPosted with the same request id. A repeat
 * identifier replaces the earlier notice for that event instead of stacking. */
int gormlin_alerts_mac_post(const char* identifier, const char* title, const char* body,
                            const char* thread, const char* activation, int request_id) {
  @autoreleasepool {
    if (!gormlin_alerts_mac_bundled() || identifier == NULL || title == NULL ||
        body == NULL || thread == NULL || activation == NULL)
      return 0;
    NSString* identifierText = [NSString stringWithUTF8String:identifier];
    NSString* titleText = [NSString stringWithUTF8String:title];
    NSString* bodyText = [NSString stringWithUTF8String:body];
    NSString* threadText = [NSString stringWithUTF8String:thread];
    NSString* activationText = [NSString stringWithUTF8String:activation];
    if (identifierText == nil || titleText == nil || bodyText == nil ||
        threadText == nil || activationText == nil)
      return 0;
    UNMutableNotificationContent* content = [[UNMutableNotificationContent alloc] init];
    [content setTitle:titleText];
    [content setBody:bodyText];
    [content setThreadIdentifier:threadText];
    [content setSound:[UNNotificationSound defaultSound]];
    [content setUserInfo:@{kGormlinActivationKey : activationText}];
    UNNotificationRequest* request = [UNNotificationRequest requestWithIdentifier:identifierText
                                                                          content:content
                                                                          trigger:nil];
#if !__has_feature(objc_arc)
    [content release];
#endif
    if (request == nil) return 0;
    int requestID = request_id;
    [[UNUserNotificationCenter currentNotificationCenter]
        addNotificationRequest:request
         withCompletionHandler:^(NSError* error) {
           goAlertsMacPosted(requestID, error != nil ? (long)[error code] : 0,
                             gormlinErrorText(error));
         }];
    return 1;
  }
}

/* NSDockTile is AppKit: set it on the main thread. The Gormlin main loop runs
 * the main run loop every pump tick, which drains the main dispatch queue. An
 * empty label clears the badge. */
int gormlin_alerts_mac_set_badge(const char* label, int sequence) {
  @autoreleasepool {
    if (NSApp == nil || label == NULL) return 0;
    NSString* text = label[0] == '\0' ? nil : [NSString stringWithUTF8String:label];
    if (label[0] != '\0' && text == nil) return 0;
    int badgeSequence = sequence;
    dispatch_async(dispatch_get_main_queue(), ^{
      NSDockTile* tile = [NSApp dockTile];
      [tile setBadgeLabel:text];
      goAlertsMacBadgeApplied(badgeSequence, tile != nil ? 1 : 0);
    });
    return 1;
  }
}
