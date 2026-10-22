#ifndef CEF_SHIM_READ_RENDER_PRIVATE_H
#define CEF_SHIM_READ_RENDER_PRIVATE_H

#define READ_FRAME_CAP 512
#define READ_TOKEN_CAP 128
#define READ_EXPRESSION_CAP (64 * 1024)
#define READ_BUNDLED_SCRIPT_CAP (1024 * 1024)
#define READ_RESULT_CAP (128 * 1024)
#define READ_CONTEXT_SLOTS 64

typedef struct {
  int used;
  int browser_id;
  int frame_len;
  int context_len;
  unsigned short frame_id[READ_FRAME_CAP];
  unsigned short context_id[READ_TOKEN_CAP];
  cef_v8context_t* context;
} read_context_slot_t;

extern unsigned short g_renderer_id[READ_TOKEN_CAP];
extern int g_renderer_len;
int render_browser_id(cef_browser_t* browser);
void render_renderer_id(void);
int render_get_actual(cef_browser_t* browser, cef_frame_t* frame,
    cef_v8context_t** context, read_context_slot_t** slot,
    unsigned short* frame_id, int* frame_len);
void render_send_result(cef_frame_t* frame, const unsigned short* op,
    int op_len, int ok, int browser_id, const unsigned short* frame_id,
    int frame_len, const unsigned short* context, int context_len,
    const unsigned short* value, int value_len, const char* error);

#endif
