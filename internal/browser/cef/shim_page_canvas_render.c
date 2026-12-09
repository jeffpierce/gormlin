//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_page_canvas_bridge.h"
#include "shim_page_canvas_script.inc"

enum { CANVAS_SCHEME_LIGHT = 1, CANVAS_SCHEME_DARK, CANVAS_SCHEME_LIGHT_LATE, CANVAS_SCHEME_DARK_LATE };
#define CANVAS_CONTEXT_LIMIT 32
#define CANVAS_REQUEST_LIMIT 4
#define CANVAS_DETAIL_LIMIT 128

typedef struct canvas_context canvas_context_t;

struct canvas_context {
  int used, browser_id, setup_cause, request_count;
  cef_v8context_t* context;
  cef_v8value_t *report, *runner;
  cef_v8handler_t* handler;
  int request_ids[CANVAS_REQUEST_LIMIT], replied[CANVAS_REQUEST_LIMIT];
  unsigned short detail[CANVAS_DETAIL_LIMIT + 1];
  int detail_len;
};

static canvas_context_t g_canvas_contexts[CANVAS_CONTEXT_LIMIT];

#include "shim_page_canvas_render_state.inc"

static canvas_context_t* find_context(cef_v8context_t* context);

static int CEF_CALLBACK report_scheme(cef_v8handler_t* self, const cef_string_t* name,
    cef_v8value_t* object, size_t count, cef_v8value_t* const* values,
    cef_v8value_t** result, cef_string_t* exception) {
  cef_v8context_t* context = p_cef_v8context_get_current_context();
  canvas_context_t* state = find_context(context);
  cef_frame_t* frame = context && context->get_frame ? context->get_frame(context) : NULL;
  unsigned short detail[CANVAS_DETAIL_LIMIT + 1];
  int id = 0, scheme = 0, cause = CANVAS_CAUSE_BAD_REQUEST, at;
  cef_string_userfree_t message = NULL;
  (void)self; (void)name; (void)exception;
  if (result) *result = p_cef_v8value_create_undefined();
  if (!state) {
    size_t i;
    if (object) object->base.release(&object->base);
    if (values) for (i = 0; i < count; i++)
      if (values[i]) values[i]->base.release(&values[i]->base);
    if (frame) frame->base.release(&frame->base);
    if (context) context->base.release(&context->base);
    return 1;
  }
  if (count >= 1 && values && values[0] && values[0]->is_int(values[0]))
    id = values[0]->get_int_value(values[0]);
  at = request_index(state, id, 0);
  if (id > 0 && at >= 0 && !state->replied[at]) {
    if (count == 4 && values[1] && values[1]->is_int(values[1]) &&
        values[2] && values[2]->is_int(values[2]) &&
        values[3] && values[3]->is_string(values[3])) {
      scheme = values[1]->get_int_value(values[1]);
      cause = values[2]->get_int_value(values[2]);
      message = values[3]->get_string_value(values[3]);
      size_t n = message && message->length > CANVAS_DETAIL_LIMIT
          ? CANVAS_DETAIL_LIMIT : message ? message->length : 0;
      if (n) memcpy(detail, message->str, n * sizeof(unsigned short));
      detail[n] = 0;
      state->replied[at] = 1;
      if (cause == CANVAS_CAUSE_NONE &&
          (scheme < CANVAS_SCHEME_LIGHT || scheme > CANVAS_SCHEME_DARK_LATE))
        cause = CANVAS_CAUSE_INVALID_SCHEME;
      send_result(frame, id, scheme, cause, detail, (int)n);
      if (message) p_cef_string_userfree_utf16_free((void*)message);
    } else {
      state->replied[at] = 1;
      send_result(frame, id, 0, CANVAS_CAUSE_BAD_REQUEST, NULL, 0);
    }
  }
  if (object) object->base.release(&object->base);
  if (values) {
    size_t i;
    for (i = 0; i < count; i++)
      if (values[i]) values[i]->base.release(&values[i]->base);
  }
  if (frame) frame->base.release(&frame->base);
  if (context) context->base.release(&context->base);
  return 1;
}

void shim_page_canvas_render_context_created(cef_browser_t* browser,
    cef_frame_t* frame, cef_v8context_t* context) {

  unsigned short code_units[4096];
  cef_string_t code, url, name;
  cef_v8value_t *factory = NULL, *runner = NULL;
  cef_v8value_t* args[1];
  cef_v8exception_t* error = NULL;
  cef_v8handler_t* api = NULL;
  cef_v8context_t* main_context = NULL;
  cef_v8handler_t* handler = NULL;
  canvas_context_t* state = NULL;
  int entered = 0, i, len;
  if (!frame || !frame->is_main || !frame->is_main(frame) ||
      !frame->get_v8_context || !context || !context->is_valid ||
      !context->is_valid(context) || !context->is_same) return;
  main_context = frame->get_v8_context(frame);
  if (!main_context) return;
  if (!context->is_same(context, main_context)) return;
  for (i = 0; i < CANVAS_CONTEXT_LIMIT; i++) {
    if (g_canvas_contexts[i].used && g_canvas_contexts[i].browser_id ==
        (browser && browser->get_identifier ? browser->get_identifier(browser) : 0)) {
      clear_context(&g_canvas_contexts[i]);
      state = &g_canvas_contexts[i];
      break;
    }
    if (!state && !g_canvas_contexts[i].used) state = &g_canvas_contexts[i];
  }
  if (!state) return;
  memset(state, 0, sizeof(*state));
  state->used = 1;
  state->browser_id = browser && browser->get_identifier ? browser->get_identifier(browser) : 0;
  state->context = context;
  context->base.add_ref(&context->base);
  if (!context->enter || !context->enter(context)) {
    state->setup_cause = CANVAS_CAUSE_CONTEXT_UNAVAILABLE;
    return;
  }
  entered = 1;
  handler = (cef_v8handler_t*)shim_rc_new(sizeof(*handler));
  if (!handler) {
    state->setup_cause = CANVAS_CAUSE_HANDLER_ALLOCATION;
    goto done;
  }
  handler->execute = report_scheme;
  api = handler;
  shim_set_str(&name, SHIM_UTF16_LITERAL("__gormlin_page_canvas_report"), 28);
  if (!p_cef_v8value_create_function) {
    state->setup_cause = CANVAS_CAUSE_REPORT_FUNCTION_CREATE;
    goto done;
  }
  api->base.add_ref(&api->base); /* create_function consumes one */
  state->report = p_cef_v8value_create_function(&name, api);
  state->handler = handler;
  handler = NULL;
  if (!state->report) {
    state->setup_cause = CANVAS_CAUSE_REPORT_FUNCTION_CREATE;
    goto done;
  }
  if (!state->report->is_function || !state->report->is_function(state->report)) {
    state->setup_cause = CANVAS_CAUSE_REPORT_FUNCTION_MISSING;
    goto done;
  }
  len = (int)strlen(canvas_probe_factory);
  if (len >= (int)(sizeof(code_units) / sizeof(code_units[0]))) {
    state->setup_cause = CANVAS_CAUSE_SCRIPT_TOO_LONG;
    goto done;
  }
  for (i = 0; i < len; i++) code_units[i] = (unsigned short)(unsigned char)canvas_probe_factory[i];
  shim_set_str(&code, code_units, len);
  memset(&url, 0, sizeof(url));
  if (!context->eval || !context->eval(context, &code, &url, 1, &factory, &error) ||
      !factory || !factory->is_function || !factory->is_function(factory)) {
    state->setup_cause = CANVAS_CAUSE_SCRIPT_EVALUATION;
    remember_exception(error, state);
    goto done;
  }
  args[0] = state->report;
  if (error) { error->base.release(&error->base); error = NULL; }
  if (factory->execute_function_with_context) {
    context->base.add_ref(&context->base);
    state->report->base.add_ref(&state->report->base);
    runner = factory->execute_function_with_context(factory, context, NULL, 1, args);
  }
  if (!runner || !runner->is_function || !runner->is_function(runner)) {
    state->setup_cause = CANVAS_CAUSE_RUNNER_FUNCTION_CREATE;
    goto done;
  }
  state->runner = runner;
  runner = NULL;
done:
  if (entered) context->exit(context);
  if (runner) runner->base.release(&runner->base);
  if (factory) factory->base.release(&factory->base);
  if (error) error->base.release(&error->base);
  if (handler) handler->base.release(&handler->base);
}

void shim_page_canvas_render_context_released(cef_v8context_t* context) {
  canvas_context_t* state = find_context(context);
  if (state) clear_context(state);
}

int shim_page_canvas_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* args;
  cef_v8context_t* context = NULL;
  cef_v8value_t *id_value = NULL, *result = NULL;
  canvas_context_t* state;
  int id = 0, at;
  if (!shim_read_name_is(message, "gormlin.page_canvas.probe.v1")) return 0;
  if (source != PID_BROWSER || !frame || !frame->is_main || !frame->is_main(frame) ||
      !message->get_argument_list) return 1;
  args = message->get_argument_list(message);
  if (!args || shim_read_arg_int(args, 0, &id) != 1 || id <= 0) {
    if (args) args->base.release(&args->base);
    return 1;
  }
  args->base.release(&args->base);
  context = frame->get_v8_context ? frame->get_v8_context(frame) : NULL;
  state = find_context(context);
  if (!state) {
    send_result(frame, id, 0, CANVAS_CAUSE_CONTEXT_UNAVAILABLE, NULL, 0);
    goto done;
  }
  at = request_index(state, id, 1);
  if (at < 0) {
    send_result(frame, id, 0, CANVAS_CAUSE_REQUEST_LIMIT, NULL, 0);
    goto done;
  }
  if (state->replied[at]) goto done;
  if (state->setup_cause) {
    state->replied[at] = 1;
    send_result(frame, id, 0, state->setup_cause, state->detail, state->detail_len);
    goto done;
  }
  if (!state->runner) {
    state->replied[at] = 1;
    send_result(frame, id, 0, CANVAS_CAUSE_REPORT_FUNCTION_MISSING, NULL, 0);
    goto done;
  }
  if (!context->enter || !context->enter(context)) {
    state->replied[at] = 1;
    send_result(frame, id, 0, CANVAS_CAUSE_CONTEXT_UNAVAILABLE, NULL, 0);
    goto done;
  }
  id_value = p_cef_v8value_create_int(id);
  if (id_value && state->runner->execute_function_with_context) {
    context->base.add_ref(&context->base);
    id_value->base.add_ref(&id_value->base);
    result = state->runner->execute_function_with_context(
        state->runner, context, NULL, 1, &id_value);
  }
  if (!state->replied[at] && !result) {
    state->replied[at] = 1;
    send_result(frame, id, 0, CANVAS_CAUSE_PROBE_EXECUTION,
        state->detail, state->detail_len);
  }
  context->exit(context);
done:
  if (result) result->base.release(&result->base);
  if (id_value) id_value->base.release(&id_value->base);
  if (context) context->base.release(&context->base);
  (void)browser;
  return 1;
}
