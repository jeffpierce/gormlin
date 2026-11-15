//go:build windows || darwin || linux

#include <stdio.h>
#include "shim_internal.h"
#include "shim_page_permission_store.h"

/* Startup sweep: clears every decision and embargo Chromium holds for the
 * permission types Gormlin governs, so old answers stop pre-empting the rules. */

fp_string_list_size_t p_cef_string_list_size = NULL;
fp_string_list_value_t p_cef_string_list_value = NULL;

static const char k_exceptions[] = "profile.content_settings.exceptions.";
static const char k_partitioned[] = "profile.content_settings.partitioned_exceptions.";
static const char k_defaults[] = "profile.default_content_setting_values.";
static const char k_embargo[] = "permission_autoblocking_data";
/* PermissionSettingsRegistry, not the scalar ContentSettingsRegistry. */
static const char k_geolocation_options[] = "geolocation_with_options";

/* The index-th governed preference: prompt kinds (a superset of media), then embargo. */
static const char* sweep_pref(int index) {
  int seen = 0;
  const char* pref;
  for (int bit = 0; bit < 32; bit++) {
    if (!shim_pp_kind(0, bit, NULL, &pref)) continue;
    if (seen++ == index) return pref;
  }
  if(seen++==index)return k_geolocation_options;
  return seen == index ? k_embargo : NULL;
}

static int wide(const char* a, const char* b, unsigned short* out, int cap) {
  int n = 0;
  for (; a != NULL && *a != '\0' && n < cap; a++) out[n++] = (unsigned char)*a;
  for (; b != NULL && *b != '\0' && n < cap; b++) out[n++] = (unsigned char)*b;
  return n;
}

static void text_append(shim_pp_sweep_t* out, const unsigned short* s, int n) {
  if (out->held_text_len + n > PP_SWEEP_TEXT_CAP) {
    out->held_text_truncated = 1;
    return;
  }
  memcpy(out->held_text + out->held_text_len, s, (size_t)n * sizeof(unsigned short));
  out->held_text_len += n;
}

static void text_ascii(shim_pp_sweep_t* out, const char* s) {
  unsigned short buf[32];
  text_append(out, buf, wide(s, NULL, buf, 32));
}

/* Appends "<pattern>=<setting>;" for one exception entry. */
static void list_entry(shim_pp_sweep_t* out, cef_dictionary_value_t* d,
                       const cef_string_t* key) {
  unsigned short setting_name[8];
  cef_string_t setting;
  char num[16] = "?";
  cef_dictionary_value_t* entry = NULL;
  text_append(out, key->str, (int)key->length);
  shim_set_str(&setting, setting_name, wide("setting", NULL, setting_name, 8));
  if (d->get_type(d, key) == VTYPE_DICTIONARY) entry = d->get_dictionary(d, key);
  if (entry != NULL && entry->get_type(entry, &setting) == VTYPE_INT)
    snprintf(num, sizeof(num), "%d", entry->get_int(entry, &setting));
  if (entry != NULL) entry->base.release(&entry->base);
  text_ascii(out, "=");
  text_ascii(out, num);
  text_ascii(out, ";");
}

static void list_keys(shim_pp_sweep_t* out, cef_dictionary_value_t* d) {
  cef_string_list_t keys;
  if (p_cef_string_list_alloc == NULL || p_cef_string_list_size == NULL ||
      p_cef_string_list_value == NULL || p_cef_string_list_free == NULL)
    return;
  keys = p_cef_string_list_alloc();
  if (keys == NULL) return;
  out->keys_listed = 1;
  if (d->get_keys(d, keys)) {
    size_t n = p_cef_string_list_size(keys);
    for (size_t i = 0; i < n; i++) {
      cef_string_t key;
      memset(&key, 0, sizeof(key));
      if (!p_cef_string_list_value(keys, i, &key)) continue;
      list_entry(out, d, &key);
      if (key.dtor != NULL) key.dtor(key.str);
    }
  }
  p_cef_string_list_free(keys);
}

/* Entry count of a dictionary preference, -1 when unreadable. */
static int held_entries(cef_preference_manager_t* pm, const cef_string_t* name,
                        shim_pp_sweep_t* listing) {
  cef_value_t* v = pm->get_preference(pm, name);
  int count = -1;
  if (v == NULL) return -1;
  if (v->get_type(v) == VTYPE_DICTIONARY) {
    cef_dictionary_value_t* d = v->get_dictionary(v);
    if (d != NULL) {
      count = (int)d->get_size(d);
      if (listing != NULL) list_keys(listing, d);
      d->base.release(&d->base);
    }
  }
  v->base.release(&v->base);
  return count;
}

static int reset_pref(cef_preference_manager_t* pm, const cef_string_t* name,
                      char* cause, size_t cap) {
  cef_string_t error;
  int ok;
  size_t n = 0;
  memset(&error, 0, sizeof(error));
  ok = pm->set_preference(pm, name, NULL, &error);
  for (; !ok && cause != NULL && error.str != NULL && n < error.length && n + 1 < cap; n++)
    cause[n] = error.str[n] < 128 ? (char)error.str[n] : '?';
  if (cause != NULL && cap > 0 && !ok) cause[n] = '\0';
  if (error.dtor != NULL) error.dtor(error.str);
  return ok;
}

int shim_page_permission_sweep(int index, shim_pp_sweep_t* out) {
  const char* pref = sweep_pref(index);
  cef_request_context_t* ctx = shim_context_for_kind(1);
  cef_preference_manager_t* pm;
  unsigned short buf[128];
  cef_string_t name;
  if (pref == NULL || out == NULL) return 0;
  memset(out, 0, sizeof(*out));
  snprintf(out->pref, sizeof(out->pref), "%s", pref);
  out->held = out->left = out->partitioned_held = out->partitioned_left = -1;
  out->default_readback_type=-1;
  if (ctx == NULL || ctx->base.get_preference == NULL || ctx->base.set_preference == NULL) {
    snprintf(out->error, sizeof(out->error), "content request context unavailable");
    return 1;
  }
  pm = &ctx->base;
  shim_set_str(&name, buf, wide(k_exceptions, pref, buf, 128));
  out->held = held_entries(pm, &name, out);
  out->cleared = reset_pref(pm, &name, out->error, sizeof(out->error));
  out->left = held_entries(pm, &name, NULL);
  /* Exact pinned WebsiteSettingsInfo prefix. No URL-pattern parsing, no
   * representative-URL reconstruction, no incidental other-type mutation. */
  shim_set_str(&name,buf,wide(k_partitioned,pref,buf,128));
  if(pm->has_preference(pm,&name)) {
    out->partitioned_held=held_entries(pm,&name,NULL);
    out->partitioned_cleared=reset_pref(pm,&name,out->error,sizeof(out->error));
    out->partitioned_left=held_entries(pm,&name,NULL);
  } else {
    out->partitioned_held=out->partitioned_left=0;out->partitioned_cleared=1;
  }
  if (pref != k_embargo) {
    shim_set_str(&name, buf, wide(k_defaults, pref, buf, 128));
    out->default_present=pm->has_preference(pm,&name);
    if (out->default_present) {
      out->default_cleared = reset_pref(pm, &name, out->error, sizeof(out->error));
      cef_value_t* value=pm->get_preference(pm,&name);
      if(value) {
        out->default_readback_type=(int)value->get_type(value);
        if(value->get_type(value)==VTYPE_INT)out->default_readback_int=value->get_int(value);
        value->base.release(&value->base);
      }
    }
  }
  return 1;
}
