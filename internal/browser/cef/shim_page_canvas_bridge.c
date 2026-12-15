//go:build windows || darwin || linux

#ifdef __APPLE__
#define _DARWIN_C_SOURCE
#endif
#include "shim_internal.h"
#if defined(_WIN32)
#include <windows.h>
#elif defined(__APPLE__)
#include <dlfcn.h>
#endif
#if defined(__linux__)
extern cef_task_runner_t* (*p_cef_task_runner_get_for_current_thread)(void);
#endif
#include "shim_page_canvas_bridge.h"
#include "shim_read_internal.h"

typedef struct {
  cef_task_t api;
  int handle, request_id;
} canvas_deadline_task_t;

int shim_page_canvas_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* args;
  unsigned short* detail = NULL;
  int id = 0, scheme = 0, cause = CANVAS_CAUSE_BAD_REQUEST, detail_len = 0;
  if (!shim_read_name_is(message, "gormlin.page_canvas.result.v1")) return 0;
  if (source != PID_RENDERER || !browser || !frame || !frame->is_main ||
      !frame->is_main(frame) || !message->get_argument_list) return 1;
  args = message->get_argument_list(message);
  if (args && shim_read_arg_int(args, 0, &id) == 1 &&
      shim_read_arg_int(args, 1, &scheme) == 1 &&
      shim_read_arg_int(args, 2, &cause) == 1 &&
      shim_read_arg_text(args, 3, 128, &detail, &detail_len) == 0)
    cause = cause < CANVAS_CAUSE_NONE || cause > CANVAS_CAUSE_BAD_REQUEST
        ? CANVAS_CAUSE_BAD_REQUEST : cause;
  if (args) args->base.release(&args->base);
  if (id > 0)
    shim_page_canvas_renderer_result(browser, id, scheme, cause, detail, detail_len);
  free(detail);
  return 1;
}

static cef_task_runner_t* page_canvas_task_runner(void) {
#if defined(_WIN32)
  HMODULE library = GetModuleHandleW(L"libcef.dll");
  typedef cef_task_runner_t* (*get_runner_t)(void);
  get_runner_t get = library
      ? (get_runner_t)GetProcAddress(library, "cef_task_runner_get_for_current_thread")
      : NULL;
  return get ? get() : NULL;
#elif defined(__APPLE__)
  typedef cef_task_runner_t* (*get_runner_t)(void);
  Dl_info info;
  void* library;
  get_runner_t get;
  if (!p_cef_initialize || !dladdr((void*)p_cef_initialize, &info)) return NULL;
  library = dlopen(info.dli_fname, RTLD_LAZY);
  if (!library) return NULL;
  get = (get_runner_t)dlsym(library, "cef_task_runner_get_for_current_thread");
  cef_task_runner_t* runner = get ? get() : NULL;
  dlclose(library);
  return runner;
#else
  return p_cef_task_runner_get_for_current_thread
      ? p_cef_task_runner_get_for_current_thread() : NULL;
#endif
}

static void CEF_CALLBACK page_canvas_deadline(cef_task_t* api) {
  canvas_deadline_task_t* task = (canvas_deadline_task_t*)api;
  shim_page_canvas_deadline_dispatch(task->handle, task->request_id);
}

void shim_page_canvas_schedule_deadline(int handle, int request_id) {
  cef_task_runner_t* runner = page_canvas_task_runner();
  canvas_deadline_task_t* task;
  int posted;
  if (!runner || !runner->post_delayed_task) {
    if (runner) runner->base.release(&runner->base);
    shim_page_canvas_deadline_failed(handle, request_id, "probe_deadline_runner_unavailable");
    return;
  }
  task = (canvas_deadline_task_t*)shim_nav_rc_new(sizeof(cef_task_t), sizeof(*task));
  if (!task) {
    runner->base.release(&runner->base);
    shim_page_canvas_deadline_failed(handle, request_id, "probe_deadline_task_unavailable");
    return;
  }
  task->handle = handle;
  task->request_id = request_id;
  task->api.execute = page_canvas_deadline;
  task->api.base.add_ref(&task->api.base);
  posted = runner->post_delayed_task(runner, &task->api, 1200);
  runner->base.release(&runner->base);
  task->api.base.release(&task->api.base);
  if (!posted)
    shim_page_canvas_deadline_failed(handle, request_id, "probe_deadline_post_failed");
}
