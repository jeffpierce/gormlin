//go:build windows || darwin || linux

#include "shim_internal.h"
#include "shim_branding.h"
#include <string.h>

/* userAgent is wrapped before, and independently of, userAgentData: an
 * insecure context exposes no userAgentData ([SecureContext]) but its requests
 * still carry the branded User-Agent header. */
int shim_branding_build_script(const char* suffix, char* code,
                               size_t capacity) {
  static const char template[] =
      "(()=>{const s='{SUFFIX}',n=navigator,p=Object.getPrototypeOf(n);"
      "const add=(a,v)=>Array.isArray(a)&&!a.some(x=>x.brand==='Gormlin Chromium')?"
      "Object.freeze([...a,{brand:'Gormlin Chromium',version:v}]):a;"
      "const ud=Object.getOwnPropertyDescriptor(p,'userAgentData'),"
      "ua=Object.getOwnPropertyDescriptor(p,'userAgent');"
      "if(!ua||!ua.get)return false;"
      "const userAgent=new Proxy(ua.get,{apply(g,r,a){const v=Reflect.apply(g,r,a);"
      "return v.endsWith(s)?v:v+s}});"
      "Object.defineProperty(p,'userAgent',{...ua,get:userAgent});"
      "if(!ud||!ud.get)return true;"
      /* Keep the WebIDL object itself. Chromium must validate the original
       * receiver and consume the caller's hint sequence exactly once. Only
       * decorate the brand lists Chromium actually returns. */
      "const proto=Object.getPrototypeOf(n.userAgentData);"
      "function brand(list){const c=list?.find(x=>x.brand==='Chromium');"
      "return c?add(list,c.version):list}"
      "function decorate(o){if(o.brands)o.brands=brand(o.brands);"
      "if(o.fullVersionList)o.fullVersionList=brand(o.fullVersionList);return o}"
      "function wrap(key,field,transform){const d=Object.getOwnPropertyDescriptor(proto,key);"
      "d[field]=new Proxy(d[field],{apply(f,r,args){return transform(Reflect.apply(f,r,args))}});"
      "Object.defineProperty(proto,key,d)}"
      "wrap('brands','get',brand);wrap('toJSON','value',decorate);"
      "wrap('getHighEntropyValues','value',result=>result.then(decorate));return true})()";
  const char* marker = strstr(template, "{SUFFIX}");
  size_t prefix, suffix_len, after;
  if (marker == NULL || suffix == NULL || strncmp(suffix, " Gormlin/", 9) != 0)
    return 0;
  for (size_t i = 9; suffix[i]; i++)
    if (!((suffix[i] >= 'a' && suffix[i] <= 'z') ||
          (suffix[i] >= 'A' && suffix[i] <= 'Z') ||
          (suffix[i] >= '0' && suffix[i] <= '9') || suffix[i] == '.' ||
          suffix[i] == '-' || suffix[i] == '_' || suffix[i] == '+')) return 0;
  prefix = (size_t)(marker - template);
  suffix_len = strlen(suffix);
  after = strlen(marker + 8);
  if (prefix + suffix_len + after + 1 > capacity) return 0;
  memcpy(code, template, prefix);
  memcpy(code + prefix, suffix, suffix_len);
  memcpy(code + prefix + suffix_len, marker + 8, after + 1);
  return 1;
}
