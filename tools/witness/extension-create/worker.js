async function create({ api, url, incognito, updateUrl, updateDelayMs = 0 }) {
  const options = url === undefined ? {} : { url };
  if (api === 'tabs') {
    const tab = await chrome.tabs.create(options);
    if (updateUrl !== undefined) {
      if (updateDelayMs > 0) await new Promise(resolve => setTimeout(resolve, updateDelayMs));
      await chrome.tabs.update(tab.id, { url: updateUrl });
    }
    return { tabId: tab.id, windowId: tab.windowId };
  }
  if (api === 'windows') {
    if (incognito) options.incognito = true;
    const window = await chrome.windows.create(options);
    return { tabId: window?.tabs?.[0]?.id, windowId: window?.id };
  }
  throw new Error(`Unknown create API ${api}`);
}

chrome.runtime.onMessage.addListener((request, _sender, respond) => {
  if (request.action !== 'create') return false;
  create(request).then(result => respond({
    ...result,
    workerBranding: { ua: navigator.userAgent, brands: navigator.userAgentData?.brands },
  }), error => respond({ error: error.message }));
  return true;
});
