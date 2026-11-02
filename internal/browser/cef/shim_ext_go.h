#ifndef CEF_SHIM_EXT_GO_H
#define CEF_SHIM_EXT_GO_H

/* What Go (extension_control.go) calls. Plain types only, so cgo needs no CEF
 * headers. All run on the CEF UI thread. */

/* Names the one hidden chrome://extensions browser. Returns 0, 1 when the
 * handle is not a live browser, or 2 when it is not a Chrome-style browser. */
int shim_ext_bind(int handle);

/* Sends a script to the bound browser's main-frame page context. The result
 * comes back through goCefExtResult under call_id. 0 accepted, 1 the browser is
 * not bound or has no main frame, 2 the request is out of bounds, 3 the main
 * frame is no longer chrome://extensions. */
/* Forgets the bound browser (and any armed folder) when it is handle. */
void shim_ext_unbind(int handle);

/* Bracket the control browser's creation: begin before it, end with the new
 * handle (0 on failure) binds it. 1 when this handle is the control browser. */
void shim_ext_creation_begin(void);
int shim_ext_creation_end(int handle);
int shim_ext_is_control(int handle);

int shim_ext_run(const unsigned short* call_id, int call_len,
                 const unsigned short* script, int script_len);

/* Arms the folder chooser: the next file dialog the bound browser opens
 * continues with this folder. 0 armed, 1 the browser is not bound, 2 the path
 * is empty or too long, 3 this build cannot answer a dialog. */
int shim_ext_dialog_arm(const unsigned short* folder, int folder_len);
void shim_ext_dialog_disarm(void);

#endif
