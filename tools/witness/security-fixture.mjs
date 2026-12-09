import http from 'node:http';

export async function startSecurityFixture() {
  const hits = [];
  const server = http.createServer((req, res) => {
    const pathname = new URL(req.url, 'http://127.0.0.1').pathname;
    hits.push({ time: new Date().toISOString(), host: req.headers.host, pathname });
    const blocked = 'http://localhost:' + server.address().port;
    res.setHeader('Cache-Control', 'no-store');
    res.setHeader('Content-Type', 'text/html');
    if (pathname === '/redirect') {
      res.writeHead(302, { Location: blocked + '/by-redirect' });
      return res.end();
    }
    if (pathname === '/link') return res.end('<title>Link fixture</title><a id="target" href="' + blocked + '/by-link">Follow</a>');
    if (pathname === '/form') return res.end('<title>Form fixture</title><form id="target" action="' + blocked + '/by-form"><input name="fixture" value="form"></form>');
    if (pathname === '/resource') return res.end('<title>Resource fixture</title><img src="' + blocked + '/by-resource">');
    const titles = { '/fresh-history': 'Fresh ordinary visit', '/sibling': 'Unblocked sibling', '/allowed': 'Allowed page' };
    return res.end('<title>' + (titles[pathname] ?? 'Fixture page') + '</title><h1>Scratch loopback fixture</h1>');
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const port = server.address().port;
  return {
    allowed: 'http://127.0.0.1:' + port,
    blocked: 'http://localhost:' + port,
    hits,
    stop: () => new Promise((resolve) => { server.close(resolve); server.closeAllConnections(); }),
  };
}
