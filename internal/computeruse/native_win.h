#ifndef GORMLIN_NATIVE_WIN_H
#define GORMLIN_NATIVE_WIN_H

#include <windows.h>
#include <stddef.h>
#include <stdint.h>

#define CU_TEXT 2048
#define CU_NAME 512
#define CU_ID 256
#define CU_PATTERNS 128

typedef struct {
    char id[CU_ID];
    char title[CU_NAME];
    char app[CU_NAME];
    uint32_t pid;
    int x, y, width, height;
    int text_truncated;
    char state[16];
} CUWindow;

typedef struct {
    char id[CU_ID];
    char parent_id[CU_ID];
    char name[CU_NAME];
    char description[CU_NAME];
    char role[64];
    char automation_id[CU_NAME];
    char class_name[CU_NAME];
    char value[CU_TEXT];
    char role_source[32];
    char patterns[CU_PATTERNS];
    char toggle_state[32];
    char expand_state[32];
    int x, y, width, height;
    int enabled, focused, focusable, has_focusable, offscreen, password;
    int selected, has_selected, read_only, has_read_only, required, has_required;
    int multiline, has_multiline;
    int level, has_level, text_truncated;
} CUElement;

int cu_init(void);
void cu_uninit(void);
int cu_input_desktop_available(void);
int cu_windows(CUWindow *out, int cap, int *count, int *truncated);
int cu_validate_window(const char *id, CUWindow *out);
int cu_foreground_window(CUWindow *out);
int cu_inspect(const char *window_id, int max_nodes, CUElement *out, int *count, int *truncated, char *cause, size_t cause_cap, int browser_semantics);
int cu_inspect_text(const char *window_id, const char *element_id, char *out, size_t out_cap, int *truncated);
int cu_screenshot(const char *window_id, unsigned char **pixels, int *width, int *height, CUWindow *window, char *cause, size_t cause_cap);
void cu_free(void *p);
int cu_uia_action(const char *window_id, const char *element_id, const char *action, const wchar_t *text, int dx, int dy, int *possible, char *cause, size_t cause_cap);
int cu_input(const char *window_id, const RECT *expected, const char *action, const char *key, const char *button, int x, int y, int to_x, int to_y, int dx, int dy, const wchar_t *text, int *possible, char *cause, size_t cause_cap);
int cu_release_input(const char *release_action, const char *key, const char *button, const wchar_t *text, char *cause, size_t cause_cap);
int cu_window_manage(const char *window_id, const char *action, int x, int y, int width, int height, const RECT *expected, CUWindow *after, int *possible, char *cause, size_t cause_cap);

#endif
