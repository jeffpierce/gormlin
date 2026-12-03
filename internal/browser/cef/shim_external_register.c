//go:build windows || darwin || linux

/* Registration of the shell's gormlin-artifacts and gormlin-objects scheme
 * handler factories (moved out of shim_external.c, which keeps the factory's
 * create callback and the resource handler it returns). */
#include "shim_internal.h"
#include "shim_external.h"

static cef_scheme_handler_factory_t* g_artifacts_factory = NULL;
static cef_scheme_handler_factory_t* g_objects_factory = NULL;
static int g_artifacts_registered = 0;
static int g_objects_registered = 0;

static void external_set_str(cef_string_t* out, const unsigned short* value) {
  shim_set_str(out, value, shim_utf16_length(value));
}

/* The kind (1 gormlin-artifacts, 2 gormlin-objects) lives in the factory's own
 * allocation, set once before the factory is registered and never written
 * again, so CEF's IO thread reads it without a lock and still gets the right
 * answer after unregister (no global is consulted). */
typedef struct {
  cef_scheme_handler_factory_t factory; /* must stay first: CEF gets &factory */
  int kind;
} external_factory_t;

int shim_external_factory_kind(cef_scheme_handler_factory_t* factory) {
  return factory == NULL ? 0 : ((external_factory_t*)factory)->kind;
}

static cef_scheme_handler_factory_t* external_factory_new(int kind) {
  /* base.size must stay the public ABI size (CEF 158 refuses to wrap a struct
   * whose size differs: FATAL ctocpp_ref_counted.h:124); kind sits after it. */
  external_factory_t* f = (external_factory_t*)shim_nav_rc_new(
      sizeof(cef_scheme_handler_factory_t), sizeof(*f));
  if (f == NULL) return NULL;
  f->factory.create = shim_external_create;
  f->kind = kind;
  return &f->factory;
}

int shim_external_register(cef_request_context_t* shell) {
  cef_string_t scheme, artifacts, objects;
  if (shell == NULL || shell->register_scheme_handler_factory == NULL) return 0;
  /* Already registered (mirrors shim_home.c g_home_registered): keep the live
   * factories; a second set would leak the first. A half-registered state
   * (a failed unregister) is not success, but is not overwritten either. */
  if (g_artifacts_registered || g_objects_registered)
    return g_artifacts_registered && g_objects_registered;
  external_set_str(&scheme, SHIM_UTF16_LITERAL("https"));
  external_set_str(&artifacts, SHIM_UTF16_LITERAL("gormlin-artifacts"));
  external_set_str(&objects, SHIM_UTF16_LITERAL("gormlin-objects"));
  g_artifacts_factory = external_factory_new(1);
  g_objects_factory = external_factory_new(2);
  if (g_artifacts_factory == NULL || g_objects_factory == NULL) goto fail;
  g_artifacts_factory->base.add_ref(&g_artifacts_factory->base);
  if (!shell->register_scheme_handler_factory(shell, &scheme, &artifacts,
                                               g_artifacts_factory)) {
    goto fail;
  }
  g_artifacts_registered = 1;
  g_objects_factory->base.add_ref(&g_objects_factory->base);
  if (!shell->register_scheme_handler_factory(shell, &scheme, &objects,
                                               g_objects_factory)) {
    goto fail;
  }
  g_objects_registered = 1;
  return 1;
fail:
  shim_external_unregister(shell);
  return 0;
}

int shim_external_unregister_checked(cef_request_context_t* shell) {
  cef_string_t scheme, artifacts, objects;
  if((g_artifacts_registered || g_objects_registered) &&
      (!shell || !shell->register_scheme_handler_factory))return 0;
  if (shell != NULL && shell->register_scheme_handler_factory != NULL) {
    external_set_str(&scheme, SHIM_UTF16_LITERAL("https"));
    external_set_str(&artifacts, SHIM_UTF16_LITERAL("gormlin-artifacts"));
    external_set_str(&objects, SHIM_UTF16_LITERAL("gormlin-objects"));
    if (g_artifacts_registered){
      if(!shell->register_scheme_handler_factory(shell, &scheme, &artifacts, NULL))return 0;
      g_artifacts_registered=0;
    }
    if (g_objects_registered){
      if(!shell->register_scheme_handler_factory(shell, &scheme, &objects, NULL))return 0;
      g_objects_registered=0;
    }
  }
  g_artifacts_registered = g_objects_registered = 0;
  if (g_artifacts_factory != NULL) {
    g_artifacts_factory->base.release(&g_artifacts_factory->base);
    g_artifacts_factory = NULL;
  }
  if (g_objects_factory != NULL) {
    g_objects_factory->base.release(&g_objects_factory->base);
    g_objects_factory = NULL;
  }
  return 1;
}
void shim_external_unregister(cef_request_context_t* shell){(void)shim_external_unregister_checked(shell);}
