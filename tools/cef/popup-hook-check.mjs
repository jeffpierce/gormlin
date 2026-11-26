import { readFile } from 'node:fs/promises';
import path from 'node:path';

// The public SDK can compile even when CEF changes where these callbacks run.
// Match each dependency inside its owning function, in execution order.
const routes = [
  ['browser_info_manager.cc', 'CefBrowserInfoManager::CanCreateWindow', [
    'handler->OnBeforePopup(', 'popup_id,', 'window_info, pending_popup->client,',
    'pending_popup->settings, pending_popup->extra_info,',
    'handler->OnBeforePopupAborted(browser.get(), popup_id);',
    'create_params.MaybeSetWindowInfo(window_info,',
    'create_params.popup_with_views_hosted_opener = ShouldCreateViewsHostedPopup(',
    'create_params.client = pending_popup->client;',
    'create_params.extra_info = pending_popup->extra_info;',
    'CefBrowserPlatformDelegate::Create(create_params);',
  ]],
  ['browser_info_manager.cc', 'CefBrowserInfoManager::WebContentsCreated', [
    'client = pending_popup->client;',
    'platform_delegate = std::move(pending_popup->platform_delegate);',
    'extra_info = pending_popup->extra_info;', 'pending_popup->new_contents = new_contents;',
  ]],
  ['browser_info_manager.cc', 'CefBrowserInfoManager::ShouldCreateViewsHostedPopup', [
    'return opener->HasView() && !opener->platform_delegate()->HasExternalParent() && !use_default_browser_creation;',
  ]],
  ['browser_host_create.cc', 'CefBrowserCreateParams::MaybeSetWindowInfo', [
    'if (!is_chrome_style || chrome_child_window::HasParentHandle(new_window_info)) {',
    'window_info = std::make_unique<CefWindowInfo>(new_window_info);',
  ]],
  ['browser_platform_delegate_create.cc', 'CefBrowserPlatformDelegate::Create', [
    'if (create_params.window_info) {',
    'DCHECK(chrome_child_window::HasParentHandle(window_info));',
    'std::make_unique<CefBrowserPlatformDelegateChromeChildWindow>(',
    'create_params.popup_with_views_hosted_opener) {',
    'std::make_unique<CefBrowserPlatformDelegateChromeViews>(',
  ]],
  ['chrome/chrome_browser_delegate.cc', 'ChromeBrowserDelegate::OnPopupWebContentsCreated', [
    'CefBrowserInfoManager::GetInstance()->WebContentsCreated(',
    'CreateBrowserHostForPopup(new_contents, settings, client, extra_info,',
  ]],
  ['chrome/chrome_browser_delegate.cc', 'ChromeBrowserDelegate::CreateBrowserHostForPopup', [
    'auto request_context_impl = opener->request_context();',
    'return CreateBrowserHost(/*browser=*/nullptr, web_contents, settings, client,',
  ]],
  ['chrome/chrome_browser_host_impl.cc', 'ChromeBrowserHostImpl::Attach', [
    'opener_id_ = opener->GetIdentifier();',
    'opener->platform_delegate()->PopupWebContentsCreated(',
    'InitializeBrowser();',
    'opener->platform_delegate()->PopupBrowserCreated(platform_delegate_.get(),',
    'OnAfterCreated();',
  ]],
  ['browser_platform_delegate.cc', 'CefBrowserPlatformDelegate::PopupBrowserCreated', [
    'auto new_browser_view = new_browser->GetBrowserView();',
    'new_platform_delegate->GetDefaultBrowserViewDelegateForPopupOpener();',
    'popup_handled = opener_delegate->OnPopupBrowserViewCreated(',
    'if (!popup_handled) { CefWindow::CreateTopLevelWindow(',
  ]],
  ['chrome/views/chrome_child_window.cc', 'OnPopupBrowserViewCreated', [
    'new_platform_delegate_impl->native_delegate()->window_info();',
    'const auto parent_handle = GetParentWidget(window_info);',
    'ChildWindowDelegate::Create(popup_browser_view, window_info, parent_handle);',
    'return true;',
  ]],
];

export async function checkPopupHook(cefRoot) {
  for (const [file, method, anchors] of routes) {
    const cefFile = `libcef/browser/${file}`;
    const source = await readFile(path.join(cefRoot, cefFile), 'utf8');
    const signature = new RegExp(`^ *[\\w:<>,*& ]*\\b${method}\\([^;{]*?\\)\\s*(?:override\\s*)?\\{`, 'm');
    const definition = signature.exec(source);
    const indent = definition?.[0].match(/^ */)[0];
    const end = definition ? source.indexOf(`\n${indent}}`, definition.index) : -1;
    if (end < 0) throw new Error(`page popup hook: ${cefFile} lost ${method}`);
    const body = source.slice(definition.index, end).replace(/\s+/g, ' ');
    let offset = 0;
    for (const anchor of anchors) {
      const found = body.indexOf(anchor, offset);
      if (found < 0) throw new Error(`page popup hook: ${cefFile} ${method} changed at ${anchor}`);
      offset = found + anchor.length;
    }
  }
  console.log('CEF page-popup hooks: original WebContents, client, parent/view, and callback order verified');
}
