#ifndef CEF_SHIM_HOME_H
#define CEF_SHIM_HOME_H

#include "include/capi/cef_app_capi.h"
#include "include/capi/cef_scheme_capi.h"
#include "include/capi/cef_request_context_capi.h"

/* Native local-document support for gormlin://home.  The handler is kept
 * inside the CEF process because its callbacks run on CEF's IO thread. */
void CEF_CALLBACK shim_home_on_register_custom_schemes(
    cef_app_t* self, cef_scheme_registrar_t* registrar);
int shim_home_register(void);
cef_scheme_handler_factory_t* shim_home_private_factory_new(void);
void shim_home_unregister(void);
int shim_home_unregister_checked(void);
int shim_home_secure_register(void); /* 1 when the secure context serves Home */
int shim_home_secure_registered(cef_request_context_t* context);
void shim_home_secure_unregister(void);
int shim_home_secure_unregister_checked(void);
int shim_home_scheme_registration_failed(void);

#endif /* CEF_SHIM_HOME_H */
