#ifndef GORMLIN_SHIM_SHELL_MENU_H_
#define GORMLIN_SHIM_SHELL_MENU_H_

#include "shim_context_menu_filter.h"

#define GORM_MENU_SHELL_BASE (MENU_ID_USER_FIRST + 32)

int shim_shell_menu_store(int handle, cef_list_value_t* args, int token,
    int count, size_t labels_start);
int shim_shell_menu_label_writes_clipboard(const unsigned short* label, int length);
void shim_shell_clipboard_arm(int handle);
void shim_shell_menu_reset(int handle);
void shim_shell_menu_close(int handle);
void shim_shell_menu_add(int handle, cef_menu_model_t* model, int context_kind,
    shim_context_menu_policy_t* policy);
int shim_shell_menu_command(int handle, int command_id, int* token, int* index,
    const unsigned short** label, int* label_len);
int shim_shell_menu_render_install(cef_browser_t* browser, cef_frame_t* frame,
    cef_v8context_t* context, cef_v8value_t* global);

#endif
