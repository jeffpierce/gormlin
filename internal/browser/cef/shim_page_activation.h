#ifndef GORMLIN_SHIM_PAGE_ACTIVATION_H
#define GORMLIN_SHIM_PAGE_ACTIVATION_H

/* The operator moved to a content tab's web page: a mouse button went down
 * in it (shim_focus_getmessage_windows.c) or the system gave it focus
 * (shim_focus_owner.c). handle = the content tab; aux = the cause below; no
 * string, coordinates or page content. Go: EventPageActivated. */
enum {
  SHIM_EV_PAGE_ACTIVATED = 25,
  SHIM_PAGE_ACTIVATED_POINTER_DOWN = 1,
  SHIM_PAGE_ACTIVATED_FOCUS = 2
};

#endif
