const probe = async source => {
  const data = navigator.userAgentData;
  return { source, ua: navigator.userAgent, brands: data?.brands,
    high: await data?.getHighEntropyValues(['architecture', 'bitness', 'fullVersionList', 'model',
      'platformVersion', 'uaFullVersion', 'wow64']) };
};
const worker = '(' + probe.toString() + ')("worker").then(row => postMessage(row), error => postMessage({error:String(error)}));';
const publish = row => fetch('/branding-results', { method: 'POST', body: JSON.stringify(row) });
const page = 'const publish = ' + publish.toString() + '; (' + probe.toString() + ')("page").then(publish);' +
  'for (const [source, url] of Object.entries({ network: "/worker.js",' +
  'blob: URL.createObjectURL(new Blob([' + JSON.stringify(worker) + '], {type:"text/javascript"})),' +
  'data: "data:text/javascript," + encodeURIComponent(' + JSON.stringify(worker) + ') })) {' +
  'const worker = new Worker(url); worker.onmessage = ({data}) => publish({...data, source});' +
  'worker.onerror = event => publish({source, error: event.message || "worker error"}); }';

export function brandingFixture(req, res, append) {
  if (req.url === '/branding-results' && req.method === 'POST') {
    let body = '';
    req.setEncoding('utf8');
    req.on('data', chunk => { body += chunk; });
    req.on('end', () => {
      try { append('branding-results', JSON.parse(body)); res.writeHead(204); }
      catch { res.writeHead(400); }
      res.end();
    });
    return true;
  }
  if (req.url === '/worker.js' || req.url === '/branding.js') {
    res.writeHead(200, { 'Content-Type': 'text/javascript', 'Cache-Control': 'no-store' });
    res.end(req.url === '/worker.js' ? worker : page);
    return true;
  }
  return false;
}
