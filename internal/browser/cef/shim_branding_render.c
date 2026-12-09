//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"

extern int goCefBrandBuildVersion(char* dest, int capacity);
extern int goCefBrandFullOverride(void);
extern void goCefBrandOutcome(int browser_id, int capture_only,
                              const char* cause);

static int build_script(char* code, size_t capacity) {
  char build[128];
  static const char template[] =
      "(()=>{const suffix=' Gormlin/{BUILD}';"
      "const nav=navigator;const ua=nav.userAgent;"
      "if(!ua||!nav.userAgentData)return false;"
      "const data=nav.userAgentData;"
      "const major=(data.brands.find(x=>x.brand==='Chromium')||{}).version;"
      "if(!major)return false;"
      "const add=(items,version)=>{if(!Array.isArray(items))return items;"
      "if(items.some(x=>x.brand==='Gormlin Chromium'))return items;"
      "return [...items,{brand:'Gormlin Chromium',version}];};"
      "const nativeGet=data.getHighEntropyValues.bind(data);"
      "const wrapped=new Proxy(data,{get(target,key){"
      "if(key==='brands')return add(target.brands,major);"
      "if(key==='getHighEntropyValues')return async hints=>{"
      "const requested=Array.from(hints||[]);"
      "const values=await nativeGet([...new Set([...requested,'uaFullVersion'])]);"
      "const result={...values,brands:add(values.brands||target.brands,major)};"
      "if(requested.includes('fullVersionList')){"
      "const full=values.uaFullVersion||"
      "(values.fullVersionList.find(x=>x.brand==='Chromium')||{}).version;"
      "if(full)result.fullVersionList=add(values.fullVersionList,full);"
      "}if(!requested.includes('uaFullVersion'))delete result.uaFullVersion;"
      "return result;};return Reflect.get(target,key,target);}});"
      "Object.defineProperty(nav,'userAgentData',{configurable:true,get:()=>wrapped});"
      "Object.defineProperty(nav,'userAgent',{configurable:true,get:()=>"
      "ua.endsWith(suffix)?ua:ua+suffix});return true;})()";
  if (!goCefBrandBuildVersion(build, sizeof(build))) return 0;
  for (size_t i = 0; build[i]; i++)
    if (!((build[i] >= 'a' && build[i] <= 'z') ||
          (build[i] >= 'A' && build[i] <= 'Z') ||
          (build[i] >= '0' && build[i] <= '9') ||
          build[i] == '.' || build[i] == '-' || build[i] == '_' ||
          build[i] == '+')) return 0;
  const char* marker = strstr(template, "{BUILD}");
  if (marker == NULL) return 0;
  size_t prefix = (size_t)(marker - template), suffix = strlen(marker + 7);
  if (prefix + strlen(build) + suffix + 1 > capacity) return 0;
  memcpy(code, template, prefix);
  memcpy(code + prefix, build, strlen(build));
  memcpy(code + prefix + strlen(build), marker + 7, suffix + 1);
  return 1;
}

static void send_outcome(cef_browser_t* browser, cef_frame_t* frame,
                         const char* cause) {
  cef_process_message_t* message = shim_read_message("gormlin.brand.frame.v1", 1);
  cef_list_value_t* list;
  unsigned short text[128];
  int n = 0;
  if (message == NULL || message->get_argument_list == NULL ||
      frame == NULL || frame->send_process_message == NULL) goto done;
  list = message->get_argument_list(message);
  if (list == NULL) goto done;
  while (cause != NULL && cause[n] != 0 && n < 127) {
    text[n] = (unsigned short)(unsigned char)cause[n];
    n++;
  }
  if (!shim_read_set_text(list, 0, text, n)) {
    list->base.release(&list->base);
    goto done;
  }
  list->base.release(&list->base);
  frame->send_process_message(frame, PID_BROWSER, message);
  return;
done:
  if (message != NULL) message->base.release(&message->base);
  if (browser != NULL) {
    const char* actual = cause != NULL ? cause : "renderer_receipt_unavailable";
    goCefBrandOutcome(browser->get_identifier(browser), 0, actual);
  }
}

void shim_branding_render_created(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context) {
  char code[4096];
  unsigned short wide[4096];
  cef_string_t script, source;
  cef_v8value_t* value = NULL;
  cef_v8exception_t* exception = NULL;
  char build[128];
  const char* cause = NULL;
  if (browser == NULL || frame == NULL || context == NULL) {
    if (browser != NULL) send_outcome(browser, frame, "renderer_context_unavailable");
    return;
  }
  if (!goCefBrandBuildVersion(build, sizeof(build))) return;
  if (goCefBrandFullOverride() || shim_frame_url_has_prefix(frame, "gormlin://shell/") ||
      (frame->is_main != NULL && frame->is_main(frame) &&
       shim_frame_url_has_prefix(frame, "about:blank"))) return;
  if (shim_webmcp_browser_kind(browser) != WEBMCP_KIND_PAGE &&
      !shim_branding_page_allowed(browser)) {
    send_outcome(browser, frame, "renderer_browser_kind_missing");
    return;
  }
  if (!build_script(code, sizeof(code))) cause = "branding_script_unavailable";
  else if (context->enter == NULL || !context->enter(context))
    cause = "renderer_context_enter_failed";
  else {
    size_t length = strlen(code);
    for (size_t i = 0; i < length; i++) wide[i] = (unsigned short)(unsigned char)code[i];
    shim_set_str(&script, wide, (int)length);
    shim_set_str(&source, SHIM_UTF16_LITERAL("gormlin://native/branding"), 25);
    int ok = context->eval(context, &script, &source, 1,
                           &value, &exception);
    if (!ok) cause = "renderer_branding_eval_failed";
    else if (value == NULL || value->is_bool == NULL || !value->is_bool(value) ||
             value->get_bool_value == NULL || !value->get_bool_value(value))
      cause = "native_user_agent_data_unavailable";
    if (exception != NULL) exception->base.release(&exception->base);
    if (value != NULL) value->base.release(&value->base);
    context->exit(context);
  }
  send_outcome(browser, frame, cause);
}

int shim_branding_browser_message(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_process_id_t source,
                                  cef_process_message_t* message) {
  cef_list_value_t* list;
  unsigned short* value = NULL;
  int length = 0, i, bid;
  char cause[128];
  if (source != PID_RENDERER || browser == NULL || message == NULL ||
      !shim_read_name_is(message, "gormlin.brand.frame.v1") ||
      message->get_argument_list == NULL) return 0;
  list = message->get_argument_list(message);
  if (list == NULL) return 0;
  if (shim_read_arg_text(list, 0, 128, &value, &length) != 0) {
    list->base.release(&list->base);
    return 0;
  }
  for (i = 0; i < length && i < (int)sizeof(cause) - 1; i++)
    cause[i] = (char)(value[i] & 0xff);
  cause[i] = 0;
  free(value);
  list->base.release(&list->base);
  bid = browser->get_identifier != NULL ? browser->get_identifier(browser) : -1;
  goCefBrandOutcome(bid, 0, cause[0] != 0 ? cause : NULL);
  (void)frame;
  return 1;
}
