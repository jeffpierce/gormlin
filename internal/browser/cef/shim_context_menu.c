//go:build windows || darwin || linux

#include "shim_internal.h"
#include "include/capi/cef_context_menu_handler_capi.h"
#include "include/capi/cef_menu_model_capi.h"
#if defined(_WIN32)
#include "shim_context_menu_native.h"
#elif defined(__APPLE__)
#include "shim_context_menu_mac.h"
#endif

extern void goCefContextMenu(int handle, int policy, int selection);
extern void goCefContextMenuCommand(int handle, int command, int performed);
extern void goCefContextMenuPresentation(int handle, int styled,
    int selected, int dpi, int high_contrast, int draw_calls,
    int font_status, int font_error, int fallback,
    unsigned int drawn_background, unsigned int requested_background);

#define GORM_MENU_BACK (MENU_ID_USER_FIRST + 1)
#define GORM_MENU_FORWARD (MENU_ID_USER_FIRST + 2)
#define GORM_MENU_RELOAD (MENU_ID_USER_FIRST + 3)
#define GORM_MENU_HOME (MENU_ID_USER_FIRST + 4)
#define GORM_MENU_OPEN_LINK_TAB (MENU_ID_USER_FIRST + 5)

/* One handler dispatches by browser context. Shell controls own their menu;
 * Browser content gets Gormlin commands instead of Chromium developer items. */
static cef_context_menu_handler_t* g_menu_handler = NULL;

static void menu_label(cef_string_t* label, const unsigned short* text) {
  shim_set_str(label, text, shim_utf16_length(text));
}

static void menu_item(cef_menu_model_t* model, int id,
                      const unsigned short* text,
                      int enabled) {
  cef_string_t label;
  if (model == NULL || model->add_item == NULL) return;
  menu_label(&label, text);
  if (model->add_item(model, id, &label) && model->set_enabled != NULL)
    model->set_enabled(model, id, enabled);
}

static int editable_command(int id) {
  return (id >= MENU_ID_UNDO && id <= MENU_ID_SELECT_ALL) ||
         (id >= MENU_ID_SPELLCHECK_SUGGESTION_0 &&
          id <= MENU_ID_ADD_TO_DICTIONARY);
}

static void keep_edit_commands(cef_menu_model_t* model) {
  size_t count;
  if (model == NULL || model->get_count == NULL ||
      model->get_command_id_at == NULL || model->remove_at == NULL) return;
  count = model->get_count(model);
  while (count > 0) {
    int id = model->get_command_id_at(model, --count);
    if (!editable_command(id)) model->remove_at(model, count);
  }
}

static int has_selection(cef_context_menu_params_t* params) {
  cef_string_userfree_t selected;
  int present;
  if (params == NULL || params->get_selection_text == NULL) return 0;
  selected = params->get_selection_text(params);
  present = selected != NULL && selected->length > 0;
  if (selected != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)selected);
  return present;
}

static int has_link(cef_context_menu_params_t* params) {
  cef_string_userfree_t link;
  int present;
  if (params == NULL || params->get_link_url == NULL) return 0;
  link = params->get_link_url(params);
  present = link != NULL && link->length > 0;
  if (link != NULL && p_cef_string_userfree_utf16_free != NULL)
    p_cef_string_userfree_utf16_free((void*)link);
  return present;
}

static int menu_handle(cef_browser_t* browser) {
  if (browser == NULL || browser->get_identifier == NULL) return 0;
  return shim_table_find_by_browser_id(browser->get_identifier(browser));
}

static void release_menu_args(cef_browser_t* browser, cef_frame_t* frame,
                              cef_context_menu_params_t* params,
                              cef_menu_model_t* model) {
  /* CefCppToCRefCounted::Wrap hands one temporary reference for each callback
   * argument. Releasing these does not release CEF's original objects, which
   * remain live when run_context_menu returns 0 for default presentation. */
  if (model != NULL) model->base.release(&model->base);
  if (params != NULL) params->base.release(&params->base);
  if (frame != NULL) frame->base.release(&frame->base);
  if (browser != NULL) browser->base.release(&browser->base);
}

static void CEF_CALLBACK before_context_menu(
    cef_context_menu_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_context_menu_params_t* params,
    cef_menu_model_t* model) {
  int handle = menu_handle(browser);
  int shell = handle > 0 && shim_slot_get(handle)->context_kind == 2;
  int editable = params != NULL && params->is_editable != NULL &&
                 params->is_editable(params);
  int selection = has_selection(params);
  int policy = 0;
  (void)self;
  if (handle > 0 && model != NULL) {
    if (editable) {
      keep_edit_commands(model);
      policy = 2; /* engine edit commands, no generic page menu */
    } else if (shell) {
      model->clear(model);
      policy = 1; /* shell page owns its own menu */
    } else {
      model->clear(model);
      menu_item(model, GORM_MENU_BACK, SHIM_UTF16_LITERAL("Back"),
                browser != NULL && browser->go_back != NULL &&
                browser->can_go_back != NULL &&
                browser->can_go_back(browser));
      menu_item(model, GORM_MENU_FORWARD, SHIM_UTF16_LITERAL("Forward"),
                browser != NULL && browser->go_forward != NULL &&
                browser->can_go_forward != NULL &&
                browser->can_go_forward(browser));
      menu_item(model, GORM_MENU_RELOAD, SHIM_UTF16_LITERAL("Reload"), 1);
      menu_item(model, GORM_MENU_HOME, SHIM_UTF16_LITERAL("Gormlin Home"), 1);
      if (has_link(params)) {
        if (model->add_separator != NULL) model->add_separator(model);
        menu_item(model, GORM_MENU_OPEN_LINK_TAB,
                  SHIM_UTF16_LITERAL("Open link in new tab"), 1);
      }
      if (selection) {
        if (model->add_separator != NULL) model->add_separator(model);
        menu_item(model, MENU_ID_COPY, SHIM_UTF16_LITERAL("Copy selection"), 1);
      }
      policy = 3; /* Browser content action menu */
    }
    goCefContextMenu(handle, policy, selection);
  }
  release_menu_args(browser, frame, params, model);
}

static int CEF_CALLBACK run_context_menu(
    cef_context_menu_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_context_menu_params_t* params,
    cef_menu_model_t* model, cef_run_context_menu_callback_t* callback) {
  int handle = menu_handle(browser);
#if defined(_WIN32)
  styled_menu_receipt_t receipt = {0};
  int styled;
  (void)self;
  styled = callback != NULL &&
      shim_context_menu_styled(browser, params, model, &receipt);
  if (styled) {
    if (receipt.selected != 0)
      callback->cont(callback, receipt.selected, EVENTFLAG_NONE);
    else callback->cancel(callback);
  }
  if (handle > 0)
    goCefContextMenuPresentation(handle, styled, receipt.selected, receipt.dpi,
        receipt.high_contrast, receipt.draw_calls, receipt.font_status,
        receipt.font_error, receipt.fallback, receipt.drawn_background,
        receipt.requested_background);
  if (callback != NULL) callback->base.release(&callback->base);
  release_menu_args(browser, frame, params, model);
  return styled;
#elif defined(__APPLE__)
  int selected = 0;
  int high_contrast = 0;
  int fallback = 0;
  int presented = callback != NULL &&
      shim_context_menu_mac_present(browser, params, model, &selected,
                                    &high_contrast, &fallback);
  (void)self;
  if (presented) {
    if (selected != 0)
      callback->cont(callback, selected, EVENTFLAG_NONE);
    else
      callback->cancel(callback);
  }
  if (handle > 0)
    goCefContextMenuPresentation(handle, presented, selected, 0,
        high_contrast, 0, 0, 0, fallback, 0xffffffffu, 0x001b1715u);
  if (callback != NULL) callback->base.release(&callback->base);
  release_menu_args(browser, frame, params, model);
  return presented;
#else
  (void)self;
  /* Unsupported platform: retain the app command model and let CEF present. */
  if (handle > 0)
    goCefContextMenuPresentation(handle, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0);
  if (callback != NULL) callback->base.release(&callback->base);
  release_menu_args(browser, frame, params, model);
  return 0;
#endif
}

static int CEF_CALLBACK context_menu_command(
    cef_context_menu_handler_t* self, cef_browser_t* browser,
    cef_frame_t* frame, cef_context_menu_params_t* params,
    int command_id, cef_event_flags_t event_flags) {
  int handle = menu_handle(browser);
  int content = handle > 0 && shim_slot_get(handle)->context_kind == 1;
  int performed = 0;
  int handled = 0;
  (void)self;
  (void)event_flags;
  if (content) {
    switch (command_id) {
      case GORM_MENU_BACK:
        handled = 1;
        if (browser->go_back != NULL && browser->can_go_back != NULL &&
            browser->can_go_back(browser)) {
          browser->go_back(browser);
          performed = 1;
        }
        break;
      case GORM_MENU_FORWARD:
        handled = 1;
        if (browser->go_forward != NULL && browser->can_go_forward != NULL &&
            browser->can_go_forward(browser)) {
          browser->go_forward(browser);
          performed = 1;
        }
        break;
      case GORM_MENU_RELOAD:
        handled = 1;
        if (browser->reload != NULL) {
          browser->reload(browser);
          performed = 1;
        }
        break;
      case GORM_MENU_HOME:
        handled = 1;
        if (browser->get_main_frame != NULL) {
          cef_frame_t* main_frame = browser->get_main_frame(browser);
          if (main_frame != NULL && main_frame->load_url != NULL) {
            cef_string_t home;
            menu_label(&home, SHIM_UTF16_LITERAL("gormlin://home/"));
            main_frame->load_url(main_frame, &home);
            performed = 1;
          }
          if (main_frame != NULL) main_frame->base.release(&main_frame->base);
        }
        break;
      case GORM_MENU_OPEN_LINK_TAB:
        handled = 1;
        if (params != NULL && params->get_link_url != NULL) {
          cef_string_userfree_t link = params->get_link_url(params);
          if (link != NULL && link->length > 0) {
            goCefEvent(handle, SHIM_EV_OPEN_LINK_TAB, link->str,
                       (int)link->length, 0);
            performed = 1; /* queued; tab creation has a separate receipt */
          }
          if (link != NULL && p_cef_string_userfree_utf16_free != NULL)
            p_cef_string_userfree_utf16_free((void*)link);
        }
        break;
    }
  }
  if (handled) goCefContextMenuCommand(handle, command_id, performed);
  release_menu_args(browser, frame, params, NULL);
  return handled;
}

static cef_context_menu_handler_t* CEF_CALLBACK get_context_menu_handler(
    cef_client_t* self) {
  (void)self;
  if (g_menu_handler != NULL)
    g_menu_handler->base.add_ref(&g_menu_handler->base);
  return g_menu_handler;
}

void shim_context_menu_install(cef_client_t* client) {
  if (client == NULL) return;
  if (g_menu_handler == NULL) {
    g_menu_handler = (cef_context_menu_handler_t*)shim_rc_new(
        sizeof(*g_menu_handler));
    if (g_menu_handler == NULL) return;
    g_menu_handler->on_before_context_menu = before_context_menu;
    g_menu_handler->run_context_menu = run_context_menu;
    g_menu_handler->on_context_menu_command = context_menu_command;
  }
  client->get_context_menu_handler = get_context_menu_handler;
}
