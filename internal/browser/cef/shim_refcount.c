//go:build windows || darwin || linux

#include "shim_internal.h"

static LONG* shim_rc_tail(cef_base_ref_counted_t* b) {
  return (LONG*)((unsigned char*)b + b->size);
}

static void CEF_CALLBACK shim_rc_add_ref(cef_base_ref_counted_t* b) {
  InterlockedIncrement(shim_rc_tail(b));
}

static int CEF_CALLBACK shim_rc_release(cef_base_ref_counted_t* b) {
  LONG n = InterlockedDecrement(shim_rc_tail(b));
  if (n == 0) {
    free(b);
    return 1;
  }
  return 0;
}

static int CEF_CALLBACK shim_rc_has_one_ref(cef_base_ref_counted_t* b) {
  return *shim_rc_tail(b) == 1;
}

static int CEF_CALLBACK shim_rc_has_at_least_one_ref(cef_base_ref_counted_t* b) {
  return *shim_rc_tail(b) >= 1;
}

void* shim_rc_new(size_t struct_size) {
  unsigned char* mem = (unsigned char*)calloc(1, struct_size + sizeof(LONG));
  cef_base_ref_counted_t* base;
  if (mem == NULL) return NULL;
  base = (cef_base_ref_counted_t*)mem;
  base->size = struct_size;
  base->add_ref = shim_rc_add_ref;
  base->release = shim_rc_release;
  base->has_one_ref = shim_rc_has_one_ref;
  base->has_at_least_one_ref = shim_rc_has_at_least_one_ref;
  *(LONG*)(mem + struct_size) = 1;
  return mem;
}
