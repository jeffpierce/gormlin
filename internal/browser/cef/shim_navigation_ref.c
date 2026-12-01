//go:build windows || darwin || linux

#include "shim_internal.h"

/* A resource handler carries immutable coordinates after the CEF ABI struct.
 * Keep cef_base_t::size at the public ABI size while putting the refcount
 * tail after the private wrapper. The returned initial ref is transferred to
 * CEF exactly like other CEF-owned callback results.
 *
 * The tail must be aligned. Callers pass storage sizes with a variable body
 * (shim_external.c: sizeof(external_resource_t) + body_len), so the raw end of
 * the storage can be any byte. An atomic increment on a misaligned counter is
 * harmless on x86 but faults on arm64: the Mac app died on Chrome_IOThread with
 * EXC_ARM_DA_ALIGN in nav_add_ref serving a pasted 919621-byte PNG (Mon
 * 2026-11-30 13:38:42 PT, 0.1.1092). So the counter sits at the storage size
 * rounded up to NAV_TAIL_ALIGN, and the header keeps that offset. */
#define NAV_TAIL_ALIGN ((size_t)8)

typedef struct {
  size_t tail_offset;
  void (*dtor)(void*); /* optional: runs once, before the storage is freed */
} nav_header_t;

static nav_header_t* nav_header(cef_base_ref_counted_t* base) {
  return ((nav_header_t*)base) - 1;
}

static LONG* nav_tail(cef_base_ref_counted_t* base) {
  return (LONG*)((unsigned char*)base + nav_header(base)->tail_offset);
}

static void CEF_CALLBACK nav_add_ref(cef_base_ref_counted_t* base) {
  InterlockedIncrement(nav_tail(base));
}

static int CEF_CALLBACK nav_release(cef_base_ref_counted_t* base) {
  LONG refs = InterlockedDecrement(nav_tail(base));
  if (refs == 0) {
    nav_header_t* header = nav_header(base);
    if (header->dtor != NULL) header->dtor(base);
    free(header);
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

void* shim_nav_rc_new_dtor(size_t api_size, size_t storage_size, void (*dtor)(void*)) {
  nav_header_t* header;
  cef_base_ref_counted_t* base;
  unsigned char* memory;
  size_t tail_offset;
  if (storage_size > (size_t)-1 - sizeof(*header) - sizeof(LONG) - NAV_TAIL_ALIGN)
    return NULL;
  tail_offset = (storage_size + NAV_TAIL_ALIGN - 1) & ~(NAV_TAIL_ALIGN - 1);
  memory = (unsigned char*)calloc(1, sizeof(*header) + tail_offset + sizeof(LONG));
  if (memory == NULL) return NULL;
  header = (nav_header_t*)memory;
  header->tail_offset = tail_offset;
  header->dtor = dtor;
  base = (cef_base_ref_counted_t*)(memory + sizeof(*header));
  base->size = api_size;
  base->add_ref = nav_add_ref;
  base->release = nav_release;
  base->has_one_ref = nav_has_one;
  base->has_at_least_one_ref = nav_has_any;
  *(LONG*)((unsigned char*)base + tail_offset) = 1;
  return base;
}

void* shim_nav_rc_new(size_t api_size, size_t storage_size) {
  return shim_nav_rc_new_dtor(api_size, storage_size, NULL);
}
