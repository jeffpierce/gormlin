const server = document.querySelector('#server-url');
const results = document.querySelector('#results');
const created = {};

function print(label, value) {
  results.textContent += `${label} ${JSON.stringify(value, null, 2)}\n`;
}

async function send(request) {
  const reply = await chrome.runtime.sendMessage(request);
  if (reply.error) throw new Error(reply.error);
  return reply;
}

async function report(button, action) {
  button.disabled = true;
  try {
    await action();
  } catch (error) {
    print('FAILED', error.message);
  } finally {
    button.disabled = false;
  }
}

print('Extension ID', chrome.runtime.id);

for (const api of ['tabs', 'windows']) {
  const create = document.querySelector(`[data-create="${api}"]`);
  const verify = document.querySelector(`[data-verify="${api}"]`);

  create.onclick = () => report(create, async () => {
    verify.disabled = true;
    const url = new URL('/extension', server.value);
    if (url.protocol !== 'http:' || url.hostname !== '127.0.0.1' || !url.port) {
      throw new Error('Enter the loopback URL printed by browser-popup-fixture.mjs.');
    }
    url.searchParams.set('api', api);
    url.searchParams.set('run', crypto.randomUUID());
    created[api] = await send({ action: 'create', api, url: url.href });
    print(`chrome.${api}.create returned`, created[api]);
    verify.disabled = false;
  });

  verify.onclick = () => report(verify, async () => {
    const result = await send({ action: 'verify', ...created[api] });
    print(`PASS ${api} IDs and fragment update`, result);
  });
}
