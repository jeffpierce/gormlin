//go:build windows || darwin || linux

#include "shim_internal.h"

/* A resource handler carries immutable coordinates after the CEF ABI struct.
 * Keep cef_base_t::size at the public ABI size while putting the refcount
 * tail after the private wrapper. The returned initial ref is transferred to
 * CEF exactly like other CEF-owned callback results. */
typedef struct { size_t storage_size; } nav_header_t;

static nav_header_t* nav_header(cef_base_ref_counted_t* base) {
  return ((nav_header_t*)base) - 1;
}

static LONG* nav_tail(cef_base_ref_counted_t* base) {
  return (LONG*)((unsigned char*)base + nav_header(base)->storage_size);
}

static void CEF_CALLBACK nav_add_ref(cef_base_ref_counted_t* base) {
  InterlockedIncrement(nav_tail(base));
}

static int CEF_CALLBACK nav_release(cef_base_ref_counted_t* base) {
  LONG refs = InterlockedDecrement(nav_tail(base));
  if (refs == 0) {
    free(nav_header(base));
    return 1;
  }
  return 0;
}

static int CEF_CALLBACK nav_has_one(cef_base_ref_counted_t* base) {
  return *nav_tail(base) == 1;
}

static int CEF_CALLBACK nav_has_any(cef_base_ref_counted_t* base) {
  return *nav_tail(base) >= 1;
}

void* shim_nav_rc_new(size_t api_size, size_t storage_size) {
  nav_header_t* header;
  cef_base_ref_counted_t* base;
  unsigned char* memory = (unsigned char*)calloc(
      1, sizeof(*header) + storage_size + sizeof(LONG));
  if (memory == NULL) return NULL;
  header = (nav_header_t*)memory;
  header->storage_size = storage_size;
  base = (cef_base_ref_counted_t*)(memory + sizeof(*header));
  base->size = api_size;
  base->add_ref = nav_add_ref;
  base->release = nav_release;
  base->has_one_ref = nav_has_one;
  base->has_at_least_one_ref = nav_has_any;
  *(LONG*)((unsigned char*)base + storage_size) = 1;
  return base;
}
