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
  cef_v8value_t* selector_probe;
  cef_v8value_t* input_observer;
} read_context_slot_t;

void render_install_selector_probe(read_context_slot_t* slot);
extern unsigned short g_renderer_id[READ_TOKEN_CAP];
extern int g_renderer_len;
int render_browser_id(cef_browser_t* browser);
int render_frame_id(cef_frame_t* frame, unsigned short* out);
void render_renderer_id(void);
int render_is_main_world(cef_frame_t* frame, cef_v8context_t* context);
int render_get_actual(cef_browser_t* browser, cef_frame_t* frame,
    cef_v8context_t** context, read_context_slot_t** slot,
    unsigned short* frame_id, int* frame_len);
void render_send_result(cef_frame_t* frame, const unsigned short* op,
    int op_len, int ok, int browser_id, const unsigned short* frame_id,
    int frame_len, const unsigned short* context, int context_len,
    const unsigned short* value, int value_len, const char* error);
void shim_input_observe_install(cef_browser_t* browser, read_context_slot_t* slot);
int shim_input_observe_render_message(cef_browser_t* browser, cef_frame_t* frame,
    cef_process_id_t source, cef_process_message_t* message);

#endif
