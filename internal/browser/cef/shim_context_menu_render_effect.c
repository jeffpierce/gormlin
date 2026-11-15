//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_read_render_private.h"

#define RENDER_EFFECT_ID_CAP 128
#define RENDER_EFFECT_TEXT_CAP (24 * 1024 * 1024)
#define RENDER_EFFECT_CAUSE_CAP 64

int shim_context_menu_render_message(cef_browser_t* browser,
    cef_frame_t* frame, cef_process_id_t source, cef_process_message_t* message) {
  cef_list_value_t* args = NULL;
  unsigned short *operation = NULL, *value_text = NULL, *pre_outcome = NULL,
                 *pre_cause = NULL;
  int operation_len = 0, value_len = 0, outcome_len = 0, cause_len = 0;
  int action = 0, png_bytes = 0, width = 0, height = 0;
  unsigned short frame_id[READ_FRAME_CAP];
  int frame_len = 0;
  int entered = 0;
  cef_v8context_t* current = NULL;
  read_context_slot_t* slot = NULL;
  cef_v8value_t *function = NULL, *result = NULL, *report = NULL;
  cef_v8value_t *values[9] = {0};
  cef_v8exception_t* exception = NULL;
  cef_string_t code, script, op_text, action_text, target_text;
  cef_string_t outcome_text, cause_text;
  static const unsigned short* function_code = SHIM_UTF16_LITERAL(
    "((report,request,action,value,preOutcome,cause,pngBytes,width,height)=>{"
    "const done=(outcome,why)=>report(request,action,outcome,why,pngBytes,width,height);"
    "if(preOutcome){done(preOutcome,cause);return}"
    "const fail=e=>{const n=e&&typeof e.name==='string'?e.name:'';"
    "const safe=['NotAllowedError','SecurityError','DataError','TypeError',"
    "'InvalidStateError','AbortError','TimeoutError','UnknownError'];"
    "if(n==='clipboard_api_unavailable')done('failed',n);else "
    "done('failed',safe.includes(n)?n:'ClipboardError')};let p;try{"
    "if(action==='copy_text'){if(!navigator.clipboard||!navigator.clipboard.writeText)"
    "throw Object.assign(new Error(),{name:'clipboard_api_unavailable'});"
    "p=navigator.clipboard.writeText(value)}else{if(!navigator.clipboard||"
    "!navigator.clipboard.write||typeof ClipboardItem==='undefined')"
    "throw Object.assign(new Error(),{name:'clipboard_api_unavailable'});"
    "const binary=atob(value),bytes=new Uint8Array(binary.length);"
    "for(let i=0;i<binary.length;i++)bytes[i]=binary.charCodeAt(i);"
    "const blob=new Blob([bytes],{type:'image/png'});"
    "p=navigator.clipboard.write([new ClipboardItem({'image/png':blob})])}"
    "const timeout=new Promise((_,reject)=>setTimeout(()=>reject("
    "Object.assign(new Error(),{name:'TimeoutError'})),15000));"
    "Promise.race([Promise.resolve(p),timeout]).then(()=>done('ok',''),fail)"
    "}catch(e){fail(e)}})");
  static const unsigned short* script_name = SHIM_UTF16_LITERAL(
      "gormlin://context-menu/clipboard.js");
  if (!shim_read_name_is(message, "gormlin.contextmenu.clipboard.request.v1"))
    return 0;
  if (source != PID_BROWSER || frame == NULL || message->get_argument_list == NULL)
    goto done;
  args = message->get_argument_list(message);
  if (args == NULL || args->get_size(args) < 8 ||
      shim_read_arg_text(args, 0, RENDER_EFFECT_ID_CAP, &operation,
                         &operation_len) != 0 ||
      shim_read_arg_int(args, 1, &action) != 1 ||
      shim_read_arg_text(args, 2, RENDER_EFFECT_TEXT_CAP, &value_text,
                         &value_len) != 0 ||
      shim_read_arg_text(args, 3, 32, &pre_outcome, &outcome_len) != 0 ||
      shim_read_arg_text(args, 4, RENDER_EFFECT_CAUSE_CAP, &pre_cause,
                         &cause_len) != 0 ||
      shim_read_arg_int(args, 5, &png_bytes) != 1 ||
      shim_read_arg_int(args, 6, &width) != 1 ||
      shim_read_arg_int(args, 7, &height) != 1 || operation_len <= 0 ||
      (action != SHIM_CONTEXT_CLIPBOARD_IMAGE &&
       action != SHIM_CONTEXT_CLIPBOARD_TEXT)) goto done;
  if (!render_get_actual(browser, frame, &current, &slot, frame_id, &frame_len) ||
      slot == NULL) {
    shim_context_menu_report_setup_failure(frame, operation, operation_len, action,
        SHIM_UTF16_LITERAL("renderer_context_unavailable"));
    goto done;
  }
  if (current->enter == NULL || !current->enter(current)) {
    shim_context_menu_report_setup_failure(frame, operation, operation_len, action,
        SHIM_UTF16_LITERAL("renderer_context_unavailable"));
    goto done;
  }
  entered = 1;
  shim_set_str(&code, function_code, shim_utf16_length(function_code));
  shim_set_str(&script, script_name, shim_utf16_length(script_name));
  if (current->eval == NULL || !current->eval(current, &code, &script, 1,
      &function, &exception) || function == NULL || function->is_function == NULL ||
      !function->is_function(function)) {
    shim_context_menu_report_setup_failure(frame, operation, operation_len, action,
        SHIM_UTF16_LITERAL("effect_script_unavailable"));
    goto exit_context;
  }
  report = shim_context_menu_create_report_function();
  if (report == NULL) {
    shim_context_menu_report_setup_failure(frame, operation, operation_len, action,
        SHIM_UTF16_LITERAL("report_callback_unavailable"));
    goto exit_context;
  }
  shim_set_str(&op_text, operation, operation_len);
  if (action == SHIM_CONTEXT_CLIPBOARD_IMAGE)
    shim_set_str(&action_text, SHIM_UTF16_LITERAL("copy_image"), 10);
  else shim_set_str(&action_text, SHIM_UTF16_LITERAL("copy_text"), 9);
  shim_set_str(&target_text, value_text, value_len);
  shim_set_str(&outcome_text, pre_outcome, outcome_len);
  shim_set_str(&cause_text, pre_cause, cause_len);
  values[0] = report;
  values[1] = p_cef_v8value_create_string(&op_text);
  values[2] = p_cef_v8value_create_string(&action_text);
  values[3] = p_cef_v8value_create_string(&target_text);
  values[4] = p_cef_v8value_create_string(&outcome_text);
  values[5] = p_cef_v8value_create_string(&cause_text);
  values[6] = p_cef_v8value_create_int != NULL ? p_cef_v8value_create_int(png_bytes) : NULL;
  values[7] = p_cef_v8value_create_int != NULL ? p_cef_v8value_create_int(width) : NULL;
  values[8] = p_cef_v8value_create_int != NULL ? p_cef_v8value_create_int(height) : NULL;
  if (values[0] != NULL && values[1] != NULL && values[2] != NULL &&
      values[3] != NULL && values[4] != NULL && values[5] != NULL &&
      values[6] != NULL && values[7] != NULL && values[8] != NULL) {
    size_t i;
    for (i = 0; i < 9; i++) values[i]->base.add_ref(&values[i]->base);
    result = function->execute_function(function, NULL, 9, values);
    if (result == NULL)
      shim_context_menu_report_setup_failure(frame, operation, operation_len, action,
          SHIM_UTF16_LITERAL("effect_execution_failed"));
  } else {
    shim_context_menu_report_setup_failure(frame, operation, operation_len, action,
        SHIM_UTF16_LITERAL("effect_argument_unavailable"));
  }
exit_context:
  if (entered && current->exit != NULL) current->exit(current);
done:
  if (result != NULL) result->base.release(&result->base);
  if (function != NULL) function->base.release(&function->base);
  if (report != NULL) report->base.release(&report->base);
  if (exception != NULL) exception->base.release(&exception->base);
  if (current != NULL) current->base.release(&current->base);
  if (args != NULL) args->base.release(&args->base);
  if (values[1] != NULL) values[1]->base.release(&values[1]->base);
  if (values[2] != NULL) values[2]->base.release(&values[2]->base);
  if (values[3] != NULL) values[3]->base.release(&values[3]->base);
  if (values[4] != NULL) values[4]->base.release(&values[4]->base);
  if (values[5] != NULL) values[5]->base.release(&values[5]->base);
  if (values[6] != NULL) values[6]->base.release(&values[6]->base);
  if (values[7] != NULL) values[7]->base.release(&values[7]->base);
  if (values[8] != NULL) values[8]->base.release(&values[8]->base);
  free(operation); free(value_text); free(pre_outcome); free(pre_cause);
  return 1;
}
