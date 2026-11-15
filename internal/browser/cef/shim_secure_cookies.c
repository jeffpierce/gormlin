//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_cookie_capi.h"

/* The secure profile's cookie manager, for the sealed jar (cmd/gormlin
 * browsersecure_jar.go). Both directions are asynchronous on the CEF UI
 * thread: a visit reports each cookie, then completion when CEF drops the
 * visitor; a set reports each cookie's result. Values cross to Go only. */

extern void goCefSecureCookie(unsigned long long request, int count, int total, unsigned short* name, int name_len,
    unsigned short* value, int value_len, unsigned short* domain, int domain_len,
    unsigned short* path, int path_len, int secure, int httponly,
    long long creation, int has_expires, long long expires, int same_site, int priority);
extern void goCefSecureCookiesVisited(unsigned long long request, int count, int total, int capped, int incomplete);
extern void goCefSecureCookieSet(unsigned long long request, int index, int success);
extern cef_cookie_manager_t* shim_profile_cookie_manager(uint64_t);
extern int shim_profile_cookie_retain(uint64_t);
extern void shim_profile_cookie_release(uint64_t);

#define SECURE_COOKIE_CAP 10000

typedef struct {
  cef_cookie_visitor_t api;
  LONG refs;
	uint64_t request;
	int count, total, capped, incomplete, accepted;
} visitor_t;

typedef struct {
  cef_set_cookie_callback_t api;
  LONG refs;
	uint64_t request;
	int index;
	LONG completed;
} set_callback_t;

static LONG ref_read(LONG* p) {
#ifdef _WIN32
  return InterlockedCompareExchange(p, 0, 0);
#else
  return __atomic_load_n(p, __ATOMIC_ACQUIRE);
#endif
}

static unsigned short* str_of(const cef_string_t* s) {
  static unsigned short empty[1] = {0};
  return s != NULL && s->str != NULL ? (unsigned short*)s->str : empty;
}
static int len_of(const cef_string_t* s) {
  return s != NULL && s->str != NULL ? (int)s->length : 0;
}

static void CEF_CALLBACK v_add_ref(cef_base_ref_counted_t* b) {
  InterlockedIncrement(&((visitor_t*)b)->refs);
}
static int CEF_CALLBACK v_release(cef_base_ref_counted_t* b) {
  visitor_t* v = (visitor_t*)b;
  if (InterlockedDecrement(&v->refs) != 0) return 0;
  goCefSecureCookiesVisited(v->request, v->count, v->total, v->capped, v->incomplete || !v->accepted);
  shim_profile_cookie_release(v->request);
  free(v);
  return 1;
}
static int CEF_CALLBACK v_has_one(cef_base_ref_counted_t* b) { return ref_read(&((visitor_t*)b)->refs) == 1; }
static int CEF_CALLBACK v_has_any(cef_base_ref_counted_t* b) { return ref_read(&((visitor_t*)b)->refs) >= 1; }

static int CEF_CALLBACK visit(cef_cookie_visitor_t* self, const cef_cookie_t* c,
                              int count, int total, int* delete_cookie) {
  visitor_t* v = (visitor_t*)self;
  if (delete_cookie != NULL) *delete_cookie = 0;
  if (c == NULL || count != v->count || total <= count || (v->count > 0 && v->total != total)) {
    v->incomplete = 1; return 0;
  }
  v->total = total;
  if (total > SECURE_COOKIE_CAP || v->count >= SECURE_COOKIE_CAP) {
    v->capped = 1;
    return 0;
  }
  v->count++;
  goCefSecureCookie(v->request, count, total, str_of(&c->name), len_of(&c->name), str_of(&c->value),
      len_of(&c->value), str_of(&c->domain), len_of(&c->domain), str_of(&c->path),
      len_of(&c->path), c->secure, c->httponly, (long long)c->creation.val, c->has_expires,
      (long long)c->expires.val, (int)c->same_site, (int)c->priority);
  return 1;
}

/* 1 when the visit began; goCefSecureCookiesVisited then reports completion. */
int shim_secure_cookies_visit(uint64_t request) {
  cef_cookie_manager_t* manager = shim_profile_cookie_manager(request);
  visitor_t* v;
  int ok;
  if (manager == NULL || request == 0 || !shim_profile_cookie_retain(request)) return 0;
  v = (visitor_t*)calloc(1, sizeof(*v));
  if (v == NULL) {
    shim_profile_cookie_release(request);
    return 0;
  }
  v->api.base.size = sizeof(cef_cookie_visitor_t);
  v->api.base.add_ref = v_add_ref;
  v->api.base.release = v_release;
  v->api.base.has_one_ref = v_has_one;
  v->api.base.has_at_least_one_ref = v_has_any;
  v->api.visit = visit;
  v->refs = 1;
  v->request = request;
  v->api.base.add_ref(&v->api.base); /* consumed by the call */
  ok = manager->visit_all_cookies(manager, &v->api);
  v->accepted = ok;
  v->api.base.release(&v->api.base);
  return ok;
}

static void CEF_CALLBACK s_add_ref(cef_base_ref_counted_t* b) {
  InterlockedIncrement(&((set_callback_t*)b)->refs);
}
static int CEF_CALLBACK s_release(cef_base_ref_counted_t* b) {
  set_callback_t* s = (set_callback_t*)b;
  if (InterlockedDecrement(&s->refs) != 0) return 0;
  if (ref_read(&s->completed) == 0) goCefSecureCookieSet(s->request, s->index, 0);
  shim_profile_cookie_release(s->request);
  free(s);
  return 1;
}
static int CEF_CALLBACK s_has_one(cef_base_ref_counted_t* b) { return ref_read(&((set_callback_t*)b)->refs) == 1; }
static int CEF_CALLBACK s_has_any(cef_base_ref_counted_t* b) { return ref_read(&((set_callback_t*)b)->refs) >= 1; }
static void CEF_CALLBACK set_complete(cef_set_cookie_callback_t* self, int success) {
  set_callback_t* s = (set_callback_t*)self;
  InterlockedIncrement(&s->completed);
  goCefSecureCookieSet(s->request, s->index, success);
}

/* 1 when CEF accepted the cookie for setting; goCefSecureCookieSet reports the
 * result. domain empty sets a host cookie for url's host. Times are
 * cef_basetime_t microseconds. */
int shim_secure_cookie_set(uint64_t request, int index,
    const unsigned short* url, int url_len, const unsigned short* name, int name_len,
    const unsigned short* value, int value_len, const unsigned short* domain, int domain_len,
    const unsigned short* path, int path_len, int secure, int httponly,
    long long creation, int has_expires, long long expires, int same_site, int priority) {
  cef_cookie_manager_t* manager = shim_profile_cookie_manager(request);
  set_callback_t* s;
  cef_string_t target;
  cef_cookie_t cookie;
  int ok;
  if (manager == NULL || !shim_profile_cookie_retain(request)) return 0;
  s = (set_callback_t*)calloc(1, sizeof(*s));
  if (s == NULL) {
    shim_profile_cookie_release(request);
    return 0;
  }
  s->api.base.size = sizeof(cef_set_cookie_callback_t);
  s->api.base.add_ref = s_add_ref;
  s->api.base.release = s_release;
  s->api.base.has_one_ref = s_has_one;
  s->api.base.has_at_least_one_ref = s_has_any;
  s->api.on_complete = set_complete;
  s->refs = 1;
  s->request = request;
  s->index = index;
  memset(&cookie, 0, sizeof(cookie));
  cookie.size = sizeof(cookie);
  shim_set_str(&target, url, url_len);
  shim_set_str(&cookie.name, name, name_len);
  shim_set_str(&cookie.value, value, value_len);
  shim_set_str(&cookie.domain, domain, domain_len);
  shim_set_str(&cookie.path, path, path_len);
  cookie.secure = secure;
  cookie.httponly = httponly;
  cookie.creation.val = creation;
  cookie.has_expires = has_expires;
  cookie.expires.val = expires;
  cookie.same_site = (cef_cookie_same_site_t)same_site;
  cookie.priority = (cef_cookie_priority_t)priority;
  s->api.base.add_ref(&s->api.base); /* consumed by the call */
  ok = manager->set_cookie(manager, &target, &cookie, &s->api);
  s->api.base.release(&s->api.base);
  return ok;
}
