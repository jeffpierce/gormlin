//go:build windows || darwin || linux

#include <stdlib.h>
#include <string.h>

#include "shim_internal.h"
#include "shim_process_switches.h"

/* The one list of switches that keeps the bundled Chromium from making any
 * network request of its own. Every OS appends it from its
 * on_before_command_line_processing, to every CEF process, and the host names
 * it in the cef.host.start receipt (process_switches). Ship blocker 2026-11-02:
 * only requests a page, the operator or an agent started may leave the machine.
 *
 * Each entry says which Chromium subsystem it silences; a switch with no
 * measured effect does not belong here (tools/cef/callhome.sh measures). */
typedef struct {
  const char* name;
  const char* value; /* NULL for a bare switch */
} callhome_switch_t;

static const callhome_switch_t k_callhome_switches[] = {
    /* Component updater: update.googleapis.com polls and edgedl downloads
     * (CRLSet, Safe Browsing lists, Widevine, MEI preload, hints...). */
    {"disable-component-update", NULL},
    /* disable-component-update does not stop update checks: the configurator's
     * EnabledComponentUpdates() always returns true. Point the update URL at a
     * URL no HTTP stack can fetch and push the first check out a year. */
    {"component-updater", "url-source=gormlin-blocked://none,initial-delay=31536000"},
    /* Umbrella for background fetchers (component updater, Safe Browsing
     * updates, network time, ...). */
    {"disable-background-networking", NULL},
    {"disable-domain-reliability", NULL},
    {"disable-sync", NULL},
    {"disable-client-side-phishing-detection", NULL},
    /* Metrics are never uploaded; this keeps them from being queued. */
    {"metrics-recording-only", NULL},
    /* No <a ping> / hyperlink auditing beacons. */
    {"no-pings", NULL},
    {"safebrowsing-disable-auto-update", NULL},
    {"disable-features",
     "OptimizationHints,OptimizationGuideModelDownloading,"
     "OptimizationHintsFetching,Translate,TranslateRankerQuery,"
     "TranslateRankerEnforcement,MediaRouter,"
     "NetworkTimeServiceQuerying,AutofillServerCommunication,"
     /* www.google.com/async/folae?udm=50: Google AI Mode eligibility,
      * AimEligibilityService, sent at startup per profile. */
     "AimEnabled,AimServerRequestOnStartupEnabled,AimServerEligibilityEnabled,"
     /* Speculative preconnect to the default search engine. */
     "PreconnectToSearch"},
};
enum {
  k_callhome_switch_count =
      (int)(sizeof(k_callhome_switches) / sizeof(k_callhome_switches[0]))
};

int shim_callhome_switch_count(void) { return k_callhome_switch_count; }

/* "name" or "name=value". */
int shim_callhome_switch_text(int i, char* out, int cap) {
  int n = 0;
  const char* p;
  if (i < 0 || i >= k_callhome_switch_count || out == NULL || cap < 1) return 0;
  for (p = k_callhome_switches[i].name; *p != '\0' && n < cap - 1; p++) out[n++] = *p;
  if (k_callhome_switches[i].value != NULL && n < cap - 1) {
    out[n++] = '=';
    for (p = k_callhome_switches[i].value; *p != '\0' && n < cap - 1; p++) out[n++] = *p;
  }
  out[n] = '\0';
  return n;
}

static int widen(const char* s, unsigned short* wide, int cap) {
  int n = 0;
  for (; *s != 0 && n < cap - 1; s++) wide[n++] = (unsigned short)(unsigned char)*s;
  return n;
}

/* Chromium and CEF already put values on some switches (CEF carries its own
 * disable-features list). append_switch_with_value replaces the old value, and
 * replacing that list crashes browser creation (observed: 0xc0000005 in
 * create_content_hwnd on CEF 156), so the old value is kept and ours appended. */
static int widen_existing(struct _cef_command_line_t* command_line,
                          const cef_string_t* name, unsigned short* wide, int cap) {
  int n = 0;
  size_t j;
  cef_string_userfree_t cur;
  if (command_line->get_switch_value == NULL) return 0;
  cur = command_line->get_switch_value(command_line, name);
  if (cur == NULL) return 0;
  for (j = 0; j < cur->length && n < cap - 2; j++) wide[n++] = cur->str[j];
  if (n > 0) wide[n++] = ',';
  if (p_cef_string_userfree_utf16_free != NULL) p_cef_string_userfree_utf16_free(cur);
  return n;
}

/* --net-log=FILE (GORMLIN_BROWSER_NET_LOG, set by the CLI before CEF starts):
 * Chromium's --log-net-log in the browser process, default capture mode, so
 * anyone can reproduce the no-call-home measurement on the real app. */
static void apply_net_log(struct _cef_command_line_t* command_line) {
  char path[1024];
  unsigned short wn[32], wv[1024];
  cef_string_t sw, value, type;
  int n, m;
#if defined(_WIN32)
  DWORD got = GetEnvironmentVariableA("GORMLIN_BROWSER_NET_LOG", path, (DWORD)sizeof(path));
  if (got == 0 || got >= sizeof(path)) return;
#else
  const char* env = getenv("GORMLIN_BROWSER_NET_LOG");
  if (env == NULL || env[0] == 0 || strlen(env) >= sizeof(path)) return;
  strcpy(path, env);
#endif
  /* Only the browser process (no --type) logs; helpers ignore the switch. */
  n = widen("type", wn, 32);
  shim_set_str(&type, wn, n);
  if (command_line->has_switch != NULL && command_line->has_switch(command_line, &type)) return;
  n = widen("log-net-log", wn, 32);
  shim_set_str(&sw, wn, n);
  m = widen(path, wv, 1024);
  shim_set_str(&value, wv, m);
  command_line->append_switch_with_value(command_line, &sw, &value);
}

/* Appends list to a comma-separated switch (enable-features, disable-features)
 * after the value Chromium or CEF already put there, which is kept. */
void shim_append_switch_list(struct _cef_command_line_t* command_line,
                             const char* name, const char* list) {
  unsigned short wn[64], wv[1024];
  cef_string_t sw, value;
  int m;
  if (command_line == NULL || command_line->append_switch_with_value == NULL) return;
  shim_set_str(&sw, wn, widen(name, wn, 64));
  m = widen_existing(command_line, &sw, wv, 512);
  m += widen(list, wv + m, 1024 - m);
  shim_set_str(&value, wv, m);
  command_line->append_switch_with_value(command_line, &sw, &value);
}

void shim_apply_callhome_switches(struct _cef_command_line_t* command_line) {
  int i;
  if (command_line == NULL) return;
  apply_net_log(command_line);
  for (i = 0; i < k_callhome_switch_count; i++) {
    unsigned short wn[64];
    cef_string_t sw;
    if (k_callhome_switches[i].value != NULL) {
      shim_append_switch_list(command_line, k_callhome_switches[i].name,
                              k_callhome_switches[i].value);
      continue;
    }
    shim_set_str(&sw, wn, widen(k_callhome_switches[i].name, wn, 64));
    command_line->append_switch(command_line, &sw);
  }
}
