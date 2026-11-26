const server = document.querySelector('#server-url');
const results = document.querySelector('#results');

function print(label, value) {
  results.textContent += `${label} ${JSON.stringify(value)}\n`;
}

print('Extension ID', chrome.runtime.id);

for (const button of document.querySelectorAll('[data-create]')) {
  button.onclick = async () => {
    const mode = button.dataset.create;
    const incognito = mode === 'incognito' || mode === 'incognito-blank';
    const api = ['tabs', 'blank', 'blank-update'].includes(mode) ? 'tabs' : 'windows';
    const method = `chrome.${api}.create`;
    button.disabled = true;
    try {
      let url, updateUrl;
      if (mode !== 'blank' && mode !== 'incognito-blank') {
        const target = new URL('/extension', server.value);
        if (target.protocol !== 'http:' || target.hostname !== '127.0.0.1' || !target.port) {
          throw new Error('Enter the loopback URL printed by fixture.mjs.');
        }
        target.searchParams.set('api', mode);
        target.searchParams.set('run', crypto.randomUUID());
        if (mode === 'blank-update') updateUrl = target.href;
        else url = target.href;
      }
      print(`${method} requested`, { mode, url, updateUrl });
      const reply = await chrome.runtime.sendMessage({ action: 'create', api, url, incognito, updateUrl, updateDelayMs: 250 });
      if (reply.error) throw new Error(reply.error);
      print(`${method} returned`, reply);
    } catch (error) {
      print(`${method} failed`, error.message);
    } finally {
      button.disabled = false;
    }
  };
}
