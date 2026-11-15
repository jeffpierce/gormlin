//go:build windows || darwin || linux
#include "shim_internal.h"

typedef struct life_window {
 struct life_window* next;
 uint64_t token,profile;
 uintptr_t native_handle;
 int kind, failed;
} life_window_t;
static life_window_t* windows;
static uint64_t next_window;

uint64_t shim_lifecycle_window_reserve(int kind) {
 // A reserved asynchronous browser may produce its window after the fence.
 // Admission belongs at creation reservation, never at owner construction.
 if(shim_lifecycle_phase==SHIM_LIFE_RETIRED) return 0;
 life_window_t* w=calloc(1,sizeof(*w));
 if(!w) return 0;
 w->token=++next_window; w->kind=kind; w->next=windows; windows=w;
 shim_lifecycle_changed(); return w->token;
}
void shim_lifecycle_window_bind(uint64_t token,uintptr_t native_handle) {
 for(life_window_t* w=windows;w;w=w->next) if(w->token==token) { w->native_handle=native_handle; return; }
}
void shim_lifecycle_window_profile(uint64_t token,uint64_t generation) {
 for(life_window_t* w=windows;w;w=w->next)if(w->token==token){w->profile=generation;return;}
}
unsigned int shim_lifecycle_profile_windows(uint64_t generation) {
 unsigned int n=0;for(life_window_t* w=windows;w;w=w->next)if(w->profile==generation)n++;return n;
}
void shim_lifecycle_window_retire(uint64_t token) {
 life_window_t** at=&windows;
 while(*at) {
  life_window_t* w=*at;
  if(w->token==token) { *at=w->next; free(w); shim_lifecycle_changed(); return; }
  at=&w->next;
 }
}
void shim_lifecycle_window_retire_handle(uintptr_t handle) {
 for(life_window_t* w=windows;w;w=w->next)
  if(handle && w->native_handle==handle) { shim_lifecycle_window_retire(w->token); return; }
}
void shim_lifecycle_window_destroy_failed(uint64_t token) {
 for(life_window_t* w=windows;w;w=w->next) if(w->token==token) { w->failed=1; shim_lifecycle_changed(); return; }
}
int shim_lifecycle_window_state(uint64_t token,uintptr_t expected_handle){
 if(!token)return -1;
 for(life_window_t* w=windows;w;w=w->next)if(w->token==token)
  return expected_handle && w->native_handle==expected_handle?1:-1;
 return 0;
}
unsigned int shim_lifecycle_window_count(int exclude_shell) {
 unsigned int n=0;
 for(life_window_t* w=windows;w;w=w->next) if(!exclude_shell || w->kind!=SHIM_WINDOW_SHELL) n++;
 return n;
}
