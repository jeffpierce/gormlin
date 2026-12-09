//go:build windows || darwin || linux

/* The Windows bootstrap client is intentionally C-only. Keep the renderer
 * bridge here so it can be linked into that child without Go callbacks. */
#ifdef GORMLIN_CEF_NATIVE_CHILD

#include "shim_internal.h"
#include "shim_branding.h"
#include "shim_read_internal.h"
#include "shim_webmcp.h"
#include <stdio.h>
#include <string.h>

static int branding_build_script(const char* suffix, char* out,
                                 size_t capacity) {
  static const char code[] =
      "(()=>{const s='{SUFFIX}',n=navigator,u=n.userAgent,d=n.userAgentData;"
      "if(!u||!d)return false;const m=(d.brands.find(x=>x.brand==='Chromium')||{}).version;"
      "if(!m)return false;const add=(a,v)=>!Array.isArray(a)||a.some(x=>x.brand==='Gormlin Chromium')?a:[...a,{brand:'Gormlin Chromium',version:v}];"
      "const native=d.getHighEntropyValues.bind(d),w=new Proxy(d,{get(t,k){"
      "if(k==='brands')return add(t.brands,m);if(k==='getHighEntropyValues')return async h=>{"
      "const q=Array.from(h||[]),v=await native([...new Set([...q,'uaFullVersion'])]),r={...v,brands:add(v.brands||t.brands,m)};"
      "if(q.includes('fullVersionList')){const f=v.uaFullVersion||(v.fullVersionList.find(x=>x.brand==='Chromium')||{}).version;"
      "if(f)r.fullVersionList=add(v.fullVersionList,f)}if(!q.includes('uaFullVersion'))delete r.uaFullVersion;return r};"
      "return Reflect.get(t,k,t)}});Object.defineProperty(n,'userAgentData',{configurable:true,get:()=>w});"
      "Object.defineProperty(n,'userAgent',{configurable:true,get:()=>u.endsWith(s)?u:u+s});return true})()";
  const char* mark = strstr(code, "{SUFFIX}");
  size_t before, suffix_len, after;
  if (mark == NULL || suffix == NULL || strncmp(suffix, " Gormlin/", 9) != 0)
    return 0;
  for (size_t i = 9; suffix[i] != 0; i++)
    if (!((suffix[i] >= 'a' && suffix[i] <= 'z') ||
          (suffix[i] >= 'A' && suffix[i] <= 'Z') ||
          (suffix[i] >= '0' && suffix[i] <= '9') || suffix[i] == '.' ||
          suffix[i] == '-' || suffix[i] == '_' || suffix[i] == '+')) return 0;
  before = (size_t)(mark - code);
  suffix_len = strlen(suffix);
  after = strlen(mark + 8);
  if (before + suffix_len + after + 1 > capacity) return 0;
  memcpy(out, code, before);
  memcpy(out + before, suffix, suffix_len);
  memcpy(out + before + suffix_len, mark + 8, after + 1);
  return 1;
}

static void branding_outcome(cef_browser_t* browser, cef_frame_t* frame,
                             const char* cause) {
  cef_process_message_t* message =
      shim_read_message("gormlin.brand.frame.v1", 1);
  cef_list_value_t* list = NULL;
  unsigned short wide[128];
  int i = 0, id = browser != NULL && browser->get_identifier != NULL
                         ? browser->get_identifier(browser) : -1;
  if (message != NULL && message->get_argument_list != NULL)
    list = message->get_argument_list(message);
  while (cause != NULL && cause[i] != 0 && i < 127) {
    wide[i] = (unsigned short)(unsigned char)cause[i];
    i++;
  }
  if (list != NULL && shim_read_set_text(list, 0, wide, i)) {
    list->base.release(&list->base);
    list = NULL;
    if (frame != NULL && frame->send_process_message != NULL) {
      frame->send_process_message(frame, PID_BROWSER, message);
      return;
    }
  }
  if (list != NULL) list->base.release(&list->base);
  if (message != NULL) message->base.release(&message->base);
  fprintf(stderr, "Gormlin UA branding renderer outcome=%s browser_id=%d cause=%s\n",
          cause == NULL ? "applied" : "failed", id,
          cause == NULL ? "receipt_transport_unavailable" : cause);
}

void shim_branding_render_created(cef_browser_t* browser, cef_frame_t* frame,
                                  cef_v8context_t* context) {
  char suffix[128] = {0}, code[4096];
  unsigned short wide[4096];
  cef_string_t script, source;
  cef_v8value_t* value = NULL;
  cef_v8exception_t* exception = NULL;
  int id = browser != NULL && browser->get_identifier != NULL
               ? browser->get_identifier(browser) : -1;
  int enabled = 0, ok = 0;
  const char* cause = NULL;
  if (browser == NULL || frame == NULL || context == NULL)
    cause = "renderer_context_unavailable";
  else if (shim_webmcp_browser_kind(browser) != WEBMCP_KIND_PAGE) return;
  else if (!shim_branding_page_config(browser, &enabled, suffix))
    cause = "renderer_frame_policy_missing";
  else if (!enabled) return;
  else if (!branding_build_script(suffix, code, sizeof(code)))
    cause = "branding_script_unavailable";
  if (cause != NULL) goto report;
  if (context->enter == NULL || !context->enter(context)) {
    cause = "renderer_context_enter_failed";
    goto report;
  }
  for (size_t i = 0; code[i] != 0; i++)
    wide[i] = (unsigned short)(unsigned char)code[i];
  shim_set_str(&script, wide, (int)strlen(code));
  shim_set_str(&source, SHIM_UTF16_LITERAL("gormlin://native/branding"), 25);
  ok = context->eval(context, &script, &source, 1, &value, &exception);
  if (!ok) cause = "renderer_branding_eval_failed";
  else if (value == NULL || value->is_bool == NULL || !value->is_bool(value) ||
           value->get_bool_value == NULL || !value->get_bool_value(value))
    cause = "native_user_agent_data_unavailable";
  if (exception != NULL) exception->base.release(&exception->base);
  if (value != NULL) value->base.release(&value->base);
  context->exit(context);
report:
  branding_outcome(browser, frame, cause);
}

#endif
