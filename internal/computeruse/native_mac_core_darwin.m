//go:build darwin && cgo

#import "native_mac.h"
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <libproc.h>
#import <unistd.h>
#import <math.h>
#import <stdlib.h>
#import <string.h>

static NSDictionary *response(BOOL ok, NSString *cause) {
    NSMutableDictionary *out = [@{@"ok": @(ok)} mutableCopy];
    if (cause.length) out[@"cause"] = cause;
    return out;
}

NSString *cu_mac_cause(NSString *cause) { return cause ?: @"native_operation_failed"; }

static uint64_t processStart(pid_t pid) {
    struct proc_bsdinfo info = {0};
    int size = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, sizeof(info));
    if (size != sizeof(info)) return 0;
    return ((uint64_t)info.pbi_start_tvsec * 1000000ULL) + info.pbi_start_tvusec;
}

NSDictionary *cu_mac_window_record(NSDictionary *record) {
    NSNumber *pid = record[(id)kCGWindowOwnerPID];
    NSNumber *wid = record[(id)kCGWindowNumber];
    NSNumber *layer = record[(id)kCGWindowLayer];
    NSDictionary *bounds = record[(id)kCGWindowBounds];
    if (!pid || !wid || !bounds || (layer && layer.intValue != 0)) return nil;
    pid_t process = pid.intValue;
    uint64_t start = processStart(process);
    if (start == 0) return nil;
    NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:process];
    CGRect rect = CGRectMake([bounds[@"X"] doubleValue], [bounds[@"Y"] doubleValue],
                             [bounds[@"Width"] doubleValue], [bounds[@"Height"] doubleValue]);
    NSString *identifier = [NSString stringWithFormat:@"macwin:%d:%llu:%u", process, start, wid.unsignedIntValue];
    return @{@"id": identifier, @"title": record[(id)kCGWindowName] ?: @"",
             @"process_id": pid, @"app": app.localizedName ?: record[(id)kCGWindowOwnerName] ?: @"",
             @"bounds": @{@"x": @((int)floor(rect.origin.x)), @"y": @((int)floor(rect.origin.y)),
                          @"width": @((int)ceil(rect.size.width)), @"height": @((int)ceil(rect.size.height))}};
}

NSDictionary *cu_mac_window_for_id(NSString *identifier) {
    if (![identifier hasPrefix:@"macwin:"]) return nil;
    NSArray<NSString *> *parts = [identifier componentsSeparatedByString:@":"];
    if (parts.count != 4) return nil;
    pid_t pid = (pid_t)parts[1].intValue;
    uint64_t start = strtoull(parts[2].UTF8String, NULL, 10);
    uint32_t wid = (uint32_t)parts[3].intValue;
    if (!pid || !start || processStart(pid) != start) return nil;
    CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
    if (!list) return nil;
    NSDictionary *found = nil;
    for (NSDictionary *record in (__bridge NSArray *)list) {
        if ([record[(id)kCGWindowOwnerPID] intValue] == pid && [record[(id)kCGWindowNumber] unsignedIntValue] == wid) {
            found = cu_mac_window_record(record); break;
        }
    }
    CFRelease(list);
    return [found[@"id"] isEqualToString:identifier] ? found : nil;
}

NSDictionary *cu_mac_windows(void) {
    CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly, kCGNullWindowID);
    if (!list) return response(NO, @"window_enumeration_failed");
    NSMutableArray *windows = [NSMutableArray array]; BOOL truncated=NO;
    for (NSDictionary *record in (__bridge NSArray *)list) {
        NSDictionary *window = cu_mac_window_record(record);
        if (window) { if(windows.count>=256){truncated=YES;break;} [windows addObject:window]; }
    }
    CFRelease(list);
    NSMutableDictionary *out = [response(YES, nil) mutableCopy];
    out[@"windows"] = windows;
    if(truncated)out[@"truncated"]=@YES;
    return out;
}

char *cu_mac_execute_json(const char *request_json) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:request_json length:strlen(request_json)];
        NSError *error = nil;
        NSDictionary *request = [NSJSONSerialization JSONObjectWithData:data options:NSJSONReadingFragmentsAllowed error:&error];
        if (![request isKindOfClass:NSDictionary.class]) return strdup("{\"ok\":false,\"cause\":\"native_request_invalid\"}");
        NSString *action = request[@"action"];
        NSDictionary *result = nil;
        // An Objective-C exception raised by any action is the reply, with its name and reason.
        // Uncaught, it aborted the helper and the caller learned only an exit code.
        @try {
        if ([action isEqualToString:@"windows"]) result = cu_mac_windows();
        else if ([action isEqualToString:@"inspect"]) result = cu_mac_inspect(request);
        else if ([action isEqualToString:@"screenshot"]) result = cu_mac_screenshot(request);
        else if ([action isEqualToString:@"release_input"]) result = cu_mac_input(request);
        else if ([action hasPrefix:@"window_"]) result = cu_mac_window_manage(request);
        else {
            NSDictionary *window = cu_mac_window_for_id(request[@"window_id"]);
            if (!window) result = response(NO, @"window_stale_or_invalid");
            else if ([action isEqualToString:@"invoke"] || [action isEqualToString:@"set_value"] ||
                     [action isEqualToString:@"toggle"] || [action isEqualToString:@"select"] ||
                     [action isEqualToString:@"expand"] || [action isEqualToString:@"collapse"] ||
                     [action isEqualToString:@"scroll_into_view"] || [action isEqualToString:@"focus"] ||
                     ([action isEqualToString:@"scroll"] && [request[@"element_id"] length]))
                result = cu_mac_ax_action(request, window);
            else result = cu_mac_input(request);
        }
        } @catch (NSException *exception) {
            result = @{@"ok":@NO, @"cause":@"native_exception", @"effect_possible":@YES,
                @"message":[NSString stringWithFormat:@"%@: %@", exception.name, exception.reason ?: @""]};
        }
        // A reply that is not JSON (raw NSData, for one) makes NSJSONSerialization raise; say so instead.
        if (result && ![NSJSONSerialization isValidJSONObject:result]) return strdup("{\"ok\":false,\"cause\":\"native_response_not_json\"}");
        NSData *encoded = [NSJSONSerialization dataWithJSONObject:result ?: response(NO, @"native_operation_failed") options:NSJSONWritingFragmentsAllowed error:&error];
        if (!encoded) return strdup("{\"ok\":false,\"cause\":\"native_response_encode_failed\"}");
        char *out = malloc(encoded.length + 1);
        if (!out) return NULL;
        memcpy(out, encoded.bytes, encoded.length); out[encoded.length] = 0;
        return out;
    }
}

void cu_mac_free(void *value) { free(value); }
