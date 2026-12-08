//go:build windows || darwin || linux
#include "shim_internal.h"

/* Use the loaded SDK's named IDs, never values copied from another Chromium.
 * Existing zoom/shortcut routing remains in the platform command handlers. */
int shim_lifecycle_command_fenced(cef_browser_t* browser,int command) {
 shim_lifecycle_browser_t* e=shim_lifecycle_find_browser(browser);
 if(shim_lifecycle_admits_creation() && (!e || shim_profile_admits_creation(e->profile)))return 0;
 if(e && !shim_profile_show_allowed(e->profile) && shim_devtools_command(command)) {
  shim_secure_surface_receipt("devtools_window", "secure_signed_out", "creation_refused", e->profile, e->browser_id, 0);
  return 1;
 }
 static const char* names[]={"IDC_DEV_TOOLS","IDC_DEV_TOOLS_CONSOLE",
  "IDC_DEV_TOOLS_DEVICES","IDC_DEV_TOOLS_INSPECT","IDC_NEW_WINDOW",
  "IDC_NEW_INCOGNITO_WINDOW","IDC_NEW_TAB","IDC_RESTORE_TAB","IDC_VIEW_SOURCE"};
 if(!p_cef_id_for_command_id_name)return 1;
 for(unsigned int i=0;i<sizeof(names)/sizeof(names[0]);i++){
  int id=p_cef_id_for_command_id_name(names[i]);if(id>=0 && id==command)return 1;
 }
 return 0;
}
/* 1 when command opens DevTools (by the loaded SDK's named IDs). */
int shim_devtools_command(int command) {
 static const char* names[]={"IDC_DEV_TOOLS","IDC_DEV_TOOLS_CONSOLE",
  "IDC_DEV_TOOLS_DEVICES","IDC_DEV_TOOLS_INSPECT","IDC_DEV_TOOLS_TOGGLE"};
 if(!p_cef_id_for_command_id_name || command<0)return 0;
 for(unsigned int i=0;i<sizeof(names)/sizeof(names[0]);i++){
  int id=p_cef_id_for_command_id_name(names[i]);if(id>=0 && id==command)return 1;
 }
 return 0;
}
