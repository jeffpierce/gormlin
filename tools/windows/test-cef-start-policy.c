/* Standalone policy regression: cc -std=c11 -Wall -Wextra -Werror
 * tools/windows/test-cef-start-policy.c -o /tmp/test-cef-start-policy
 * This fixture never starts CEF, touches the system token, or loads a DLL. */
#include "../../internal/browser/cef/shim_windows_start_policy.h"
#include <assert.h>
#include <string.h>

int main(void) {
  wchar_t* utility[] = {L"app", L" -TYPE=utility ", L"/service-sandbox-type=none"};
  shim_windows_role_t r = shim_windows_role(3, utility);
  assert(!shim_windows_child_refusal(r) && shim_windows_child_exempt(r));

  wchar_t* duplicate[] = {L"app", L"--type=gpu-process", L"/TYPE=utility", L"--service-sandbox-type=none"};
  r = shim_windows_role(4, duplicate);
  assert(!strcmp(shim_windows_child_refusal(r), "ambiguous_switches"));
  assert(!shim_windows_child_exempt(r));

  wchar_t* duplicate_service[] = {L"app", L"--type=utility", L"--service-sandbox-type=network", L"--service-sandbox-type=none"};
  r = shim_windows_role(4, duplicate_service);
  assert(!strcmp(shim_windows_child_refusal(r), "ambiguous_switches"));
  assert(!shim_windows_child_exempt(r));

  wchar_t* disabled[] = {L"app", L"--type=renderer", L"/NO-SANDBOX"};
  r = shim_windows_role(3, disabled);
  assert(!strcmp(shim_windows_child_refusal(r), "sandbox_disabled_by_switch"));

  wchar_t* trailing[] = {L"app", L"--type=utility", L"--", L"--service-sandbox-type=none"};
  r = shim_windows_role(4, trailing);
  assert(!shim_windows_child_refusal(r) && !shim_windows_child_exempt(r));

  wchar_t* single[] = {L"app", L"--single-argument", L"--type=renderer"};
  r = shim_windows_role(3, single);
  assert(r.types == 0);

  assert(!strcmp(shim_windows_target_refusal(0, 1, 1, 0, 0), "target_services_missing"));
  assert(!strcmp(shim_windows_target_refusal(1, 0, 1, 0, 0), "token_query_failed"));
  assert(!strcmp(shim_windows_target_refusal(1, 1, 0, 0, 0), "token_not_confined"));
  assert(!strcmp(shim_windows_target_refusal(1, 1, 1, 0, 0x2000), "token_not_confined"));
  assert(!shim_windows_target_refusal(1, 1, 1, 0, 0x1000));
  assert(!shim_windows_target_refusal(1, 1, 0, 1, 0x2000));
}
