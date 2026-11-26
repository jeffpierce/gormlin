#ifndef CEF_SHIM_INPUT_OBSERVE_H
#define CEF_SHIM_INPUT_OBSERVE_H

enum {
  SHIM_INPUT_ARM_SENT,
  SHIM_INPUT_ARM_UNAVAILABLE,
  SHIM_INPUT_ARM_STALE,
};

/* Read-only observer traffic. The native input functions still own injection. */
int shim_input_observe_arm(int handle, const unsigned short* request, int request_len,
    int browser_id, const unsigned short* frame, int frame_len,
    const unsigned short* renderer, int renderer_len,
    const unsigned short* context, int context_len,
    int kind, int spec1, int spec2, int spec3);
int shim_input_observe_matches(int handle, int browser_id,
    const unsigned short* frame, int frame_len);

#endif
