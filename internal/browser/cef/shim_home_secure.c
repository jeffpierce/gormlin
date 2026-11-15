//go:build windows || darwin || linux
#include "shim_internal.h"
#include "shim_home.h"
extern cef_scheme_handler_factory_t* shim_home_factory(void);
static cef_request_context_t* registered;
int shim_home_secure_registered(cef_request_context_t* context) {
 return context && registered==context;
}

int shim_home_secure_register(void) {
 cef_request_context_t* context=shim_secure_context();
 cef_scheme_handler_factory_t* factory=shim_home_factory();
 if(registered==context && context)return 1;
 if(registered || !context || !factory)return 0;
 cef_string_t scheme,domain;
 shim_set_str(&scheme,SHIM_UTF16_LITERAL("gormlin"),7);
 shim_set_str(&domain,SHIM_UTF16_LITERAL("home"),4);
 factory->base.add_ref(&factory->base);
 /* CEF's CToCpp wrapper consumes this call reference, including failure. */
 if(!context->register_scheme_handler_factory(context,&scheme,&domain,factory))return 0;
 context->base.base.add_ref(&context->base.base);registered=context;
 return 1;
}
int shim_home_secure_unregister_exact(cef_request_context_t* context) {
 if(!registered)return 1;
 if(registered!=context)return 0;
 cef_string_t scheme,domain;
 shim_set_str(&scheme,SHIM_UTF16_LITERAL("gormlin"),7);
 shim_set_str(&domain,SHIM_UTF16_LITERAL("home"),4);
 if(!context->register_scheme_handler_factory(context,&scheme,&domain,NULL))return 0;
 registered=NULL;
 context->base.base.release(&context->base.base);return 1;
}
void shim_home_secure_unregister(void) {
 if(registered)shim_home_secure_unregister_exact(registered);
}
int shim_home_secure_unregister_checked(void){return !registered || shim_home_secure_unregister_exact(registered);}
