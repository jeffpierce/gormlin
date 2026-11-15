//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_cookie_capi.h"

extern cef_request_context_t* shim_profile_context_acquire(uint64_t, uint64_t);
extern int shim_profile_generation_ready(uint64_t, uint64_t);
extern void goCefSecureCookieReady(unsigned long long operation, int success);
extern void goCefSecureCookieReleased(unsigned long long operation);

/* This bounded table owns cookie operations, not profiles or copied results.
 * Every callback holds its operation. No table lock crosses a CEF call. */
typedef struct cookie_operation {
  uint64_t id;
  LONG refs, ready, root_owned;
  cef_request_context_t* context;
  cef_cookie_manager_t* manager;
  struct cookie_operation* next;
} cookie_operation_t;

typedef struct {
  cef_completion_callback_t api;
  LONG refs, completed;
  uint64_t operation;
} cookie_ready_t;

static cookie_operation_t* operations;
static LONG table_lock;
static int operation_count;

static LONG atomic_read(LONG* p) {
#ifdef _WIN32
  return InterlockedCompareExchange(p, 0, 0);
#else
  return __atomic_load_n(p, __ATOMIC_ACQUIRE);
#endif
}
static int claim(LONG* p) {
#ifdef _WIN32
  return InterlockedCompareExchange(p, 1, 0) == 0;
#else
  LONG expected = 0;
  return __atomic_compare_exchange_n(p, &expected, 1, 0, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE);
#endif
}
static void unlock(void) {
#ifdef _WIN32
  InterlockedExchange(&table_lock, 0);
#else
  __atomic_store_n(&table_lock, 0, __ATOMIC_RELEASE);
#endif
}
static void lock(void) { while (!claim(&table_lock)) {} }
static cookie_operation_t* find(uint64_t id) {
  cookie_operation_t* op;
  for (op = operations; op != NULL; op = op->next) if (op->id == id) return op;
  return NULL;
}

int shim_profile_cookie_retain(uint64_t id) {
  cookie_operation_t* op;
  lock();
  op = find(id);
  if (op != NULL) InterlockedIncrement(&op->refs);
  unlock();
  return op != NULL;
}

void shim_profile_cookie_release(uint64_t id) {
  cookie_operation_t *op, **link;
  lock();
  op = find(id);
  if (op == NULL || InterlockedDecrement(&op->refs) != 0) { unlock(); return; }
  for (link = &operations; *link != op; link = &(*link)->next) {}
  *link = op->next;
  operation_count--;
  unlock();
  if (op->manager != NULL) op->manager->base.release(&op->manager->base);
  op->context->base.base.release(&op->context->base.base);
  goCefSecureCookieReleased(id);
  free(op);
}

/* Root relinquishment is idempotent and distinct from callback ref releases. */
void shim_profile_cookie_root_release(uint64_t id) {
  cookie_operation_t* op;
  int release = 0;
  lock();
  op = find(id);
  if (op != NULL && op->root_owned) { op->root_owned = 0; release = 1; }
  unlock();
  if (release) shim_profile_cookie_release(id);
}

cef_cookie_manager_t* shim_profile_cookie_manager(uint64_t id) {
  cookie_operation_t* op;
  cef_cookie_manager_t* manager = NULL;
  lock();
  op = find(id);
  if (op != NULL && op->ready == 1) manager = op->manager;
  unlock();
  return manager; /* borrowed; caller already owns an operation claim */
}

static void ready_result(cookie_ready_t* r, int success) {
  cookie_operation_t* op;
  if (!claim(&r->completed)) return;
  lock();
  op = find(r->operation);
  if (op != NULL) op->ready = success ? 1 : -1;
  unlock();
  goCefSecureCookieReady(r->operation, success);
}
static void CEF_CALLBACK r_add(cef_base_ref_counted_t* b) { InterlockedIncrement(&((cookie_ready_t*)b)->refs); }
static int CEF_CALLBACK r_release(cef_base_ref_counted_t* b) {
  cookie_ready_t* r = (cookie_ready_t*)b;
  if (InterlockedDecrement(&r->refs) != 0) return 0;
  ready_result(r, 0);
  shim_profile_cookie_release(r->operation);
  free(r);
  return 1;
}
static int CEF_CALLBACK r_one(cef_base_ref_counted_t* b) { return atomic_read(&((cookie_ready_t*)b)->refs) == 1; }
static int CEF_CALLBACK r_any(cef_base_ref_counted_t* b) { return atomic_read(&((cookie_ready_t*)b)->refs) > 0; }
static void CEF_CALLBACK r_complete(cef_completion_callback_t* self) { ready_result((cookie_ready_t*)self, 1); }

/* UI boundary. 0: no operation; 1: manager initialization accepted;
 * -1: operation exists but manager creation failed (root still needs release). */
int shim_profile_cookie_open(uint64_t epoch, uint64_t generation, uint64_t id) {
  cef_request_context_t* context;
  cookie_operation_t* op;
  cookie_ready_t* r;
  cef_cookie_manager_t* manager;
  if (id == 0 || !shim_profile_generation_ready(epoch, generation)) return 0;
  context = shim_profile_context_acquire(epoch, generation);
  if (context == NULL || context->get_cookie_manager == NULL) {
    if (context != NULL) context->base.base.release(&context->base.base);
    return 0;
  }
  op = (cookie_operation_t*)calloc(1, sizeof(*op));
  r = (cookie_ready_t*)calloc(1, sizeof(*r));
  if (op == NULL || r == NULL) {
    free(op); free(r); context->base.base.release(&context->base.base); return 0;
  }
  op->id = id; op->refs = 1; op->root_owned = 1; op->context = context;
  lock();
  if (operation_count >= 64 || find(id) != NULL) {
    unlock(); free(op); free(r); context->base.base.release(&context->base.base); return 0;
  }
  op->next = operations; operations = op; operation_count++;
  unlock();
  r->refs = 1; r->operation = id;
  r->api.base.size = sizeof(cef_completion_callback_t);
  r->api.base.add_ref = r_add; r->api.base.release = r_release;
  r->api.base.has_one_ref = r_one; r->api.base.has_at_least_one_ref = r_any;
  r->api.on_complete = r_complete;
  shim_profile_cookie_retain(id);
  r_add(&r->api.base); /* transferred to CEF */
  manager = context->get_cookie_manager(context, &r->api);
  lock(); op->manager = manager; unlock();
  if (manager == NULL) ready_result(r, 0);
  r_release(&r->api.base);
  return manager != NULL ? 1 : -1;
}
