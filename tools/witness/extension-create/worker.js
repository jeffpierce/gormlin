async function create(api, url) {
  if (api === 'tabs') {
    const tab = await chrome.tabs.create({ url });
    return { tabId: tab.id, windowId: tab.windowId, url };
  }

  const window = await chrome.windows.create({ url });
  const tab = window.tabs?.[0] ?? (await chrome.tabs.query({ windowId: window.id }))[0];
  if (tab?.id == null) throw new Error(`Created window ${window.id} has no tab`);
  return { tabId: tab.id, windowId: window.id, url };
}

async function verify({ tabId, windowId, url }) {
  const tab = await chrome.tabs.get(tabId);
  const updatedUrl = `${url}#verified`;
  if (tab.url !== url && tab.url !== updatedUrl) {
    throw new Error(`Tab ${tabId} has not loaded the fixture URL: ${tab.url}`);
  }

  const updated = await chrome.tabs.update(tabId, { url: updatedUrl });
  const window = await chrome.windows.get(windowId, { populate: true });
  if (updated.id !== tabId || updated.windowId !== windowId || window.id !== windowId ||
      !window.tabs?.some(tab => tab.id === tabId)) {
    throw new Error(`Expected original tab ${tabId} in original window ${windowId}`);
  }
  return { tabId, windowId, updatedUrl };
}

chrome.runtime.onMessage.addListener((request, _sender, respond) => {
  const result = request.action === 'create' ? create(request.api, request.url) : verify(request);
  result.then(respond, error => respond({ error: error.message }));
  return true;
});
