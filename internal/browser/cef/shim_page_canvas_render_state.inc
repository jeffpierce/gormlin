static int send_result(cef_frame_t* frame, int id, int scheme, int cause,
                       const unsigned short* detail, int detail_len) {
  cef_process_message_t* message = shim_read_message("gormlin.page_canvas.result.v1", 4);
  cef_list_value_t* args = message && message->get_argument_list
      ? message->get_argument_list(message) : NULL;
  cef_string_t text;
  memset(&text, 0, sizeof(text));
  if (detail_len > 0) shim_set_str(&text, detail, detail_len);
  if (!args || !args->set_int(args, 0, id) ||
      !args->set_int(args, 1, scheme) || !args->set_int(args, 2, cause) ||
      !args->set_string(args, 3, &text)) {
    if (args) args->base.release(&args->base);
    if (message) message->base.release(&message->base);
    return 0;
  }
  args->base.release(&args->base);
  if (!frame || !frame->send_process_message) {
    message->base.release(&message->base);
    return 0;
  }
  frame->send_process_message(frame, PID_BROWSER, message);
  return 1;
}
static int context_same(cef_v8context_t* a, cef_v8context_t* b) {
  if (!a || !b || !a->is_same) return 0;
  b->base.add_ref(&b->base); /* is_same consumes its non-self argument */
  return a->is_same(a, b);
}

static void clear_context(canvas_context_t* state) {
  if (state->runner) state->runner->base.release(&state->runner->base);
  if (state->report) state->report->base.release(&state->report->base);
  if (state->handler) state->handler->base.release(&state->handler->base);
  if (state->context) state->context->base.release(&state->context->base);
  memset(state, 0, sizeof(*state));
}

static canvas_context_t* find_context(cef_v8context_t* context) {
  int i;
  for (i = 0; context && i < CANVAS_CONTEXT_LIMIT; i++)
    if (g_canvas_contexts[i].used &&
        context_same(g_canvas_contexts[i].context, context)) return &g_canvas_contexts[i];
  return NULL;
}

static int request_index(canvas_context_t* state, int id, int add) {
  int i;
  for (i = 0; i < state->request_count; i++)
    if (state->request_ids[i] == id) return i;
  if (!add || state->request_count >= CANVAS_REQUEST_LIMIT) return -1;
  i = state->request_count++;
  state->request_ids[i] = id;
  state->replied[i] = 0;
  return i;
}

static void remember_exception(cef_v8exception_t* error, canvas_context_t* state) {
  cef_string_userfree_t text;
  size_t n;
  if (!error || !error->get_message || !p_cef_string_userfree_utf16_free) return;
  text = error->get_message(error);
  if (!text) return;
  n = text->length > CANVAS_DETAIL_LIMIT ? CANVAS_DETAIL_LIMIT : text->length;
  if (n) memcpy(state->detail, text->str, n * sizeof(unsigned short));
  state->detail[n] = 0;
  state->detail_len = (int)n;
  p_cef_string_userfree_utf16_free((void*)text);
}
