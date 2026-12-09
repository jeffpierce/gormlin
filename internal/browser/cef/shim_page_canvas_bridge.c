//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_canvas_bridge.h"

enum { CANVAS_SCHEME_LIGHT = 1, CANVAS_SCHEME_DARK, CANVAS_SCHEME_LIGHT_LATE, CANVAS_SCHEME_DARK_LATE };
enum { CANVAS_CAUSE_CONTEXT = 1, CANVAS_CAUSE_REPORT, CANVAS_CAUSE_EVAL };

typedef struct {
  cef_v8handler_t api;
  int request_id;
} canvas_report_handler_t;

static int send_result(cef_frame_t* frame, int id, int scheme, int cause) {
  cef_process_message_t* message = shim_read_message("gormlin.page_canvas.result.v1", 3);
  cef_list_value_t* args = message && message->get_argument_list
      ? message->get_argument_list(message) : NULL;
  if (args == NULL || !args->set_int(args, 0, id) ||
      !args->set_int(args, 1, scheme) || !args->set_int(args, 2, cause)) {
    if (args) args->base.release(&args->base);
    if (message) message->base.release(&message->base);
    return 0;
  }
  args->base.release(&args->base);
  if (frame == NULL || frame->send_process_message == NULL) {
    message->base.release(&message->base);
    return 0;
  }
  frame->send_process_message(frame, PID_BROWSER, message);
  return 1;
}

static int CEF_CALLBACK report_scheme(cef_v8handler_t* self, const cef_string_t* name,
    cef_v8value_t* object, size_t count, cef_v8value_t* const* values,
    cef_v8value_t** result, cef_string_t* exception) {
  canvas_report_handler_t* handler = (canvas_report_handler_t*)self;
  cef_v8context_t* context = p_cef_v8context_get_current_context();
  cef_frame_t* frame = context && context->get_frame ? context->get_frame(context) : NULL;
  int scheme = 0;
  (void)name; (void)object; (void)exception;
  if (result) *result = p_cef_v8value_create_undefined();
  if (count == 1 && values && values[0] && values[0]->is_int &&
      values[0]->is_int(values[0]) && values[0]->get_int_value)
    scheme = values[0]->get_int_value(values[0]);
  if (scheme < CANVAS_SCHEME_LIGHT || scheme > CANVAS_SCHEME_DARK_LATE) scheme = 0;
  if (frame) send_result(frame, handler->request_id, scheme, scheme ? 0 : CANVAS_CAUSE_REPORT);
  if (frame) frame->base.release(&frame->base);
  if (context) context->base.release(&context->base);
  if (object) object->base.release(&object->base);
  if (values) {
    size_t i;
    for (i = 0; i < count; i++) if (values[i]) values[i]->base.release(&values[i]->base);
  }
  return 1;
}

static int install_probe(cef_frame_t* frame, int id) {
  static const char script[] =
    "(() => { const report=window.__gormlinPageCanvasReport; if(!report)return false;"
    "let observer,settled=false; const finish=late=>{if(settled)return;settled=true;"
    "observer?.disconnect(); const root=document.documentElement;"
    "let scheme=root?getComputedStyle(root).colorScheme:'normal';"
    "if(scheme==='normal')scheme=document.querySelector('meta[name=\"color-scheme\" i]')?.content||'normal';"
    "const supported=scheme.toLowerCase().trim().split(/\\s+/);"
    "let dark=supported.includes('dark')&&(!supported.includes('light')||matchMedia('(prefers-color-scheme: dark)').matches);"
    "if(!supported.includes('dark')&&!supported.includes('light')){"
    "const solid=e=>{const c=e&&getComputedStyle(e).backgroundColor,m=c&&c.match(/\\d+(?:\\.\\d+)?/g);"
    "return m&&m.length>=3&&Number(m[3]??1)>0?m:null;}; const rgb=solid(document.body)||solid(root);"
    "if(rgb)dark=(Number(rgb[0])*299+Number(rgb[1])*587+Number(rgb[2])*114)<128000; }"
    "report((dark?2:1)+(late?2:0));};"
    "if(typeof PerformanceObserver!=='undefined'&&PerformanceObserver.supportedEntryTypes?.includes('paint')){"
    "observer=new PerformanceObserver(entries=>{if(entries.getEntriesByName('first-paint').length)finish(false);});"
    "observer.observe({type:'paint',buffered:true});}"
    "const afterLoad=()=>{if(!settled)requestAnimationFrame(()=>requestAnimationFrame(()=>finish(true)));};"
    "if(document.readyState==='complete')afterLoad();else addEventListener('load',afterLoad,{once:true});return true;})()";
  cef_v8context_t* context = frame && frame->get_v8_context ? frame->get_v8_context(frame) : NULL;
  cef_v8value_t* global = NULL;
  cef_v8value_t* function = NULL;
  canvas_report_handler_t* handler = NULL;
  cef_string_t key, code, url;
  unsigned short code_units[4096];
  cef_v8value_t* value = NULL;
  cef_v8exception_t* exception = NULL;
  int entered = 0, ok = 0;
  if (!context || !context->is_valid || !context->is_valid(context) ||
      !context->enter || !context->enter(context)) goto done;
  entered = 1;
  handler = (canvas_report_handler_t*)shim_nav_rc_new(sizeof(cef_v8handler_t), sizeof(*handler));
  if (!handler) goto done;
  handler->request_id = id;
  handler->api.execute = report_scheme;
  shim_set_str(&key, SHIM_UTF16_LITERAL("__gormlinPageCanvasReport"), 25);
  handler->api.base.add_ref(&handler->api.base);
  function = p_cef_v8value_create_function(&key, &handler->api);
  handler->api.base.release(&handler->api.base);
  handler = NULL;
  global = context->get_global(context);
  if (!function || !global || !global->set_value_bykey ||
      !global->set_value_bykey(global, &key, function, 0)) goto done;
  size_t script_len = strlen(script), i;
  if (script_len >= sizeof(code_units) / sizeof(code_units[0])) goto done;
  for (i = 0; i < script_len; i++) code_units[i] = (unsigned short)(unsigned char)script[i];
  shim_set_str(&code, code_units, (int)script_len);
  memset(&url, 0, sizeof(url));
  ok = context->eval && context->eval(context, &code, &url, 1, &value, &exception);
  if (!ok) send_result(frame, id, 0, CANVAS_CAUSE_EVAL);
done:
  if (entered) context->exit(context);
  if (exception) exception->base.release(&exception->base);
  if (value) value->base.release(&value->base);
  if (global) global->base.release(&global->base);
  if (function) function->base.release(&function->base);
  if (handler) handler->api.base.release(&handler->api.base);
  if (context) context->base.release(&context->base);
  return ok;
}

int shim_page_canvas_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* args;
  int id = 0;
  if (!shim_read_name_is(message, "gormlin.page_canvas.probe.v1")) return 0;
  if (source != PID_BROWSER || !frame || !frame->is_main || !frame->is_main(frame) ||
      !message->get_argument_list) return 1;
  args = message->get_argument_list(message);
  if (!args || shim_read_arg_int(args, 0, &id) != 1 || id <= 0) {
    if (args) args->base.release(&args->base);
    send_result(frame, id, 0, CANVAS_CAUSE_EVAL);
    return 1;
  }
  args->base.release(&args->base);
  if (!install_probe(frame, id)) send_result(frame, id, 0, CANVAS_CAUSE_CONTEXT);
  (void)browser;
  return 1;
}

int shim_page_canvas_browser_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* args;
  int id = 0, scheme = 0, cause = 0;
  if (!shim_read_name_is(message, "gormlin.page_canvas.result.v1")) return 0;
  if (source != PID_RENDERER || !browser || !frame || !frame->is_main || !frame->is_main(frame) ||
      !message->get_argument_list) return 1;
  args = message->get_argument_list(message);
  if (!args || shim_read_arg_int(args, 0, &id) != 1 ||
      shim_read_arg_int(args, 1, &scheme) != 1 || shim_read_arg_int(args, 2, &cause) != 1) {
    if (args) args->base.release(&args->base);
    shim_page_canvas_renderer_result(browser, id, 0, CANVAS_CAUSE_EVAL);
    return 1;
  }
  args->base.release(&args->base);
  shim_page_canvas_renderer_result(browser, id, scheme, cause);
  return 1;
}
