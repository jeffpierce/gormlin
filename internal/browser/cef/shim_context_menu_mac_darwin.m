//go:build darwin

#import <AppKit/AppKit.h>

#include "shim_internal.h"
#include "shim_context_menu_mac.h"

#define MENU_MAX_ITEMS 48

@interface GormlinContextMenuChoice : NSObject {
 @public
  int command;
}
- (void)choose:(id)sender;
@end

@implementation GormlinContextMenuChoice
- (void)choose:(id)sender { command = (int)[sender tag]; }
@end

static int usable_model(cef_menu_model_t* model, size_t* count) {
  if (model == NULL || model->get_count == NULL ||
      model->get_command_id_at == NULL || model->get_type_at == NULL ||
      model->get_label_at == NULL || model->is_enabled_at == NULL)
    return 0;
  *count = model->get_count(model);
  if (*count > MENU_MAX_ITEMS) return 0;
  for (size_t i = 0; i < *count; ++i)
    if (model->get_type_at(model, i) == MENUITEMTYPE_SUBMENU) return 0;
  return 1;
}

static NSString* menu_title(cef_menu_model_t* model, size_t index) {
  cef_string_userfree_t raw = model->get_label_at(model, index);
  size_t length = raw == NULL ? 0 : raw->length;
  if (length > 127) length = 127;
  NSString* title = length == 0 ? @"" :
      [NSString stringWithCharacters:(const unichar*)raw->str length:length];
  if (raw != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)raw);
  return title;
}

static void fill_menu(NSMenu* menu, GormlinContextMenuChoice* choice,
                      cef_menu_model_t* model, size_t count) {
  for (size_t i = 0; i < count; ++i) {
    cef_menu_item_type_t type = model->get_type_at(model, i);
    if (type == MENUITEMTYPE_SEPARATOR) {
      [menu addItem:[NSMenuItem separatorItem]];
      continue;
    }
    NSMenuItem* item = [menu addItemWithTitle:menu_title(model, i)
                                    action:@selector(choose:)
                             keyEquivalent:@""];
    [item setTarget:choice];
    [item setTag:model->get_command_id_at(model, i)];
    [item setEnabled:model->is_enabled_at(model, i) != 0];
  }
}

static NSPoint menu_point(NSView* view, cef_context_menu_params_t* params) {
  NSEvent* event = [NSApp currentEvent];
  if (event != nil && [event window] == [view window] &&
      ([event type] == NSEventTypeRightMouseDown ||
       ([event type] == NSEventTypeLeftMouseDown &&
        ([event modifierFlags] & NSEventModifierFlagControl) != 0)))
    return [view convertPoint:[event locationInWindow] fromView:nil];
  if (event != nil && [event type] == NSEventTypeKeyDown)
    return NSMakePoint(NSMidX([view bounds]), NSMidY([view bounds]));
  int x = params != NULL && params->get_xcoord != NULL ?
      params->get_xcoord(params) : -1;
  int y = params != NULL && params->get_ycoord != NULL ?
      params->get_ycoord(params) : -1;
  NSRect bounds = [view bounds];
  if (x < 0 || y < 0)
    return NSMakePoint(NSMidX(bounds), NSMidY(bounds));
  return NSMakePoint(x, [view isFlipped] ? y : NSHeight(bounds) - y);
}

int shim_context_menu_mac_present(cef_browser_t* browser,
                                  cef_context_menu_params_t* params,
                                  cef_menu_model_t* model,
                                  int* selected, int* high_contrast,
                                  int* fallback) {
  cef_browser_host_t* host;
  size_t count;
  if (selected != NULL) *selected = 0;
  if (high_contrast != NULL) *high_contrast = 0;
  if (fallback != NULL) *fallback = 0;
  if (browser == NULL || browser->get_host == NULL ||
      selected == NULL || fallback == NULL) {
    if (fallback != NULL) *fallback = 10;
    return 0;
  }
  if (!usable_model(model, &count)) { *fallback = 11; return 0; }
  host = browser->get_host(browser);
  if (host == NULL || host->get_window_handle == NULL) {
    if (host != NULL) host->base.release(&host->base);
    *fallback = 12;
    return 0;
  }
  void* native_view = host->get_window_handle(host);
  host->base.release(&host->base);
  if (native_view == NULL) { *fallback = 13; return 0; }
  @autoreleasepool {
    NSView* view = (NSView*)native_view; /* CEF macOS window handle is NSView*. */
    if (![view isKindOfClass:[NSView class]] || [view window] == nil ||
        ![NSThread isMainThread]) {
      *fallback = 14;
      return 0;
    }
    if (count == 0) return 1; /* Suppress a generic engine menu. */
    GormlinContextMenuChoice* choice = [[GormlinContextMenuChoice alloc] init];
    NSMenu* menu = [[NSMenu alloc] initWithTitle:@"Gormlin"];
    /* The app's shell uses a dark palette. AppKit keeps native focus,
     * keyboard navigation, VoiceOver names, and increased contrast. */
    [menu setAppearance:[NSAppearance appearanceNamed:NSAppearanceNameDarkAqua]];
    if (high_contrast != NULL)
      *high_contrast = [[NSWorkspace sharedWorkspace]
          accessibilityDisplayShouldIncreaseContrast] ? 1 : 0;
    fill_menu(menu, choice, model, count);
    [menu popUpMenuPositioningItem:nil atLocation:menu_point(view, params)
                           inView:view];
    *selected = choice->command;
#if !__has_feature(objc_arc)
    [menu release];
    [choice release];
#endif
    return 1;
  }
}
