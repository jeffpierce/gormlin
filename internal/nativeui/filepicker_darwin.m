//go:build darwin

#import <AppKit/AppKit.h>
#import <CoreFoundation/CoreFoundation.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
  _Atomic int refs;
  _Atomic int status; /* 0 pending, 1 selected, 2 cancelled, 3 owner, 4 OS */
  _Atomic int cancel_requested;
  uintptr_t owner;
  int directories;
  char* title;
  char* initial;
  char* path;
  NSOpenPanel* panel; /* main thread only; released before status is terminal */
} mac_picker_task;

static void task_release(mac_picker_task* task) {
  if (atomic_fetch_sub(&task->refs, 1) != 1) return;
  free(task->title);
  free(task->initial);
  free(task->path);
  free(task);
}

static char* copy_string(const char* value) {
  size_t length = strlen(value);
  char* copy = malloc(length + 1);
  if (copy != NULL) memcpy(copy, value, length + 1);
  return copy;
}

static int view_contains(NSView* view, void* target) {
  if (view == nil) return 0;
  if ((void*)view == target) return 1;
  for (NSView* child in [view subviews])
    if (view_contains(child, target)) return 1;
  return 0;
}

static NSWindow* owned_window(uintptr_t owner) {
  void* target = (void*)owner;
  if (target == NULL || NSApp == nil) return nil;
  /* CEF's window handle may be NSWindow* or a hosted NSView*. Compare only
   * against live AppKit objects; never dereference an arbitrary/stale handle. */
  for (NSWindow* window in [NSApp windows]) {
    if ((void*)window == target || view_contains([window contentView], target))
      return window;
  }
  return nil;
}

static void begin_task(mac_picker_task* task) {
  @autoreleasepool {
    if (atomic_load(&task->cancel_requested)) {
      atomic_store(&task->status, 2);
      return;
    }
    NSWindow* window = owned_window(task->owner);
    if (window == nil) {
      atomic_store(&task->status, 3);
      return;
    }
    NSOpenPanel* panel = [NSOpenPanel openPanel];
    if (panel == nil) {
      atomic_store(&task->status, 4);
      return;
    }
    [panel retain];
    task->panel = panel;
    [panel setCanChooseDirectories:task->directories ? YES : NO];
    [panel setCanChooseFiles:task->directories ? NO : YES];
    [panel setAllowsMultipleSelection:NO];
    [panel setCanCreateDirectories:NO];
    [panel setTreatsFilePackagesAsDirectories:NO];
    NSString* title = [NSString stringWithUTF8String:task->title];
    if (title != nil) [panel setTitle:title];
    if (task->initial[0] != 0) {
      NSString* path = [NSString stringWithUTF8String:task->initial];
      if (path != nil) [panel setDirectoryURL:[NSURL fileURLWithPath:path isDirectory:YES]];
    }
    atomic_fetch_add(&task->refs, 1);
    [panel beginSheetModalForWindow:window completionHandler:^(NSModalResponse response) {
      @autoreleasepool {
        int status = 2;
        if (!atomic_load(&task->cancel_requested) && response == NSModalResponseOK) {
          NSURL* selected = [panel URL];
          const char* path = selected != nil && [selected isFileURL]
              ? [[selected path] UTF8String] : NULL;
          if (path != NULL) {
            task->path = copy_string(path);
            status = task->path != NULL ? 1 : 4;
          } else {
            status = 4;
          }
        }
        task->panel = nil;
        [panel release];
        atomic_store(&task->status, status);
        task_release(task);
      }
    }];
    if (atomic_load(&task->cancel_requested)) [panel cancel:nil];
  }
}

void* mac_picker_start(uintptr_t owner, int directories, const char* title,
                       const char* initial) {
  if (title == NULL || initial == NULL) return NULL;
  mac_picker_task* task = calloc(1, sizeof(*task));
  if (task == NULL) return NULL;
  task->owner = owner;
  atomic_store(&task->refs, 1);
  task->directories = directories;
  task->title = copy_string(title);
  task->initial = copy_string(initial);
  if (task->title == NULL || task->initial == NULL) {
    free(task->title);
    free(task->initial);
    free(task);
    return NULL;
  }
  atomic_fetch_add(&task->refs, 1);
  CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
    begin_task(task);
    task_release(task);
  });
  CFRunLoopWakeUp(CFRunLoopGetMain());
  return task;
}

int mac_picker_poll(void* opaque, const char** path) {
  mac_picker_task* task = opaque;
  int status = atomic_load(&task->status);
  if (path != NULL) *path = status == 1 ? task->path : NULL;
  return status;
}

void mac_picker_cancel(void* opaque) {
  mac_picker_task* task = opaque;
  if (atomic_load(&task->status) != 0) return;
  atomic_store(&task->cancel_requested, 1);
  atomic_fetch_add(&task->refs, 1);
  CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
    if (task->panel != nil) [task->panel cancel:nil];
    task_release(task);
  });
  CFRunLoopWakeUp(CFRunLoopGetMain());
}

void mac_picker_free(void* opaque) {
  mac_picker_task* task = opaque;
  if (task == NULL) return;
  task_release(task);
}
