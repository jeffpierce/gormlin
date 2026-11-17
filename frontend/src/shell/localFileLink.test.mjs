import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import { documentFileTarget, fileFolder, fileName, localFileKind, localFileTarget } from './localFileLink.ts';

const kinds = JSON.parse(await readFile(new URL('../../../contracts/catalog/local-file-kinds.v1.json', import.meta.url), 'utf8'));

test('every full-path form is read as a local file and sent as written after normalising', () => {
  const cases = [
    ['/C:/Users/me/projects/app/docs/some-plan-2026-11-16.md', 'C:/Users/me/projects/app/docs/some-plan-2026-11-16.md'],
    ['/c:/dir/file.ext', 'c:/dir/file.ext'],
    ['C:\\dir\\file.ext', 'C:\\dir\\file.ext'],
    // react-markdown percent-encodes a backslash before the link component sees it.
    ['C:%5Cdir%5Cfile.ext', 'C:\\dir\\file.ext'],
    ['C:/dir/file.ext', 'C:/dir/file.ext'],
    ['file:///C:/dir/file.ext', 'C:/dir/file.ext'],
    ['file:///home/x/file.ext', '/home/x/file.ext'],
    ['/home/x/file.ext', '/home/x/file.ext'],
    ['file:///C:/my%20dir/plan%23two.md', 'C:/my dir/plan#two.md'],
    ['/home/x/caf%C3%A9.md', '/home/x/café.md'],
  ];
  for (const [href, path] of cases) assert.deepEqual(localFileTarget(href), { path }, href);
});

test('a line suffix is split off into the line', () => {
  assert.deepEqual(localFileTarget('/home/x/main.go:42'), { path: '/home/x/main.go', line: 42 });
  assert.deepEqual(localFileTarget('C:\\dir\\main.go:42:7'), { path: 'C:\\dir\\main.go', line: 42 });
  assert.deepEqual(localFileTarget('file:///C:/dir/main.go#L42'), { path: 'C:/dir/main.go', line: 42 });
  assert.deepEqual(localFileTarget('/C:/dir/main.go#L42C7'), { path: 'C:/dir/main.go', line: 42 });
  assert.deepEqual(localFileTarget('/home/x/plan.md#next-steps'), { path: '/home/x/plan.md' });
});

test('a relative path, a web link and a script link are not local files', () => {
  for (const href of ['docs/plan.md', './plan.md', 'javascript:alert(1)', 'https://example.com/a.md', 'mailto:a@b.c', '//server/share/a.md', 'file://server/share/a.md', '', undefined]) {
    assert.equal(localFileTarget(href), null, String(href));
  }
});

test('inside a document a relative link resolves against the document folder', () => {
  assert.deepEqual(documentFileTarget('other.md', 'C:\\docs\\plans'), { path: 'C:\\docs\\plans\\other.md' });
  assert.deepEqual(documentFileTarget('../x.md#L3', '/home/x/docs'), { path: '/home/x/docs/../x.md', line: 3 });
  assert.deepEqual(documentFileTarget('img/chart%20one.png', 'C:/docs'), { path: 'C:/docs/img/chart one.png' });
  assert.deepEqual(documentFileTarget('/home/x/a.md', '/elsewhere'), { path: '/home/x/a.md' });
  for (const href of ['#section', 'https://example.com', 'javascript:alert(1)', '']) assert.equal(documentFileTarget(href, '/home/x'), null, href);
});

test('markdown renders in the app, images and pages open in the Browser, everything else in the editor', () => {
  for (const path of ['C:/d/plan.md', '/h/README.MARKDOWN']) assert.equal(localFileKind(path, kinds), 'document', path);
  for (const path of ['/h/a.png', 'C:\\d\\b.JPG', '/h/c.jpeg', '/h/d.gif', '/h/e.webp', '/h/f.svg', '/h/g.bmp', '/h/h.avif', '/h/i.html', '/h/j.HTM', '/h/k.pdf']) {
    assert.equal(localFileKind(path, kinds), 'browser', path);
  }
  for (const path of ['/h/main.go', 'C:/d/notes.txt', '/h/Makefile', '/h/.env', '/h/archive.md.bak']) assert.equal(localFileKind(path, kinds), 'editor', path);
});

test('file name and folder read either separator', () => {
  assert.equal(fileName('C:\\dir\\plan.md'), 'plan.md');
  assert.equal(fileName('/home/x/plan.md'), 'plan.md');
  assert.equal(fileFolder('C:\\dir\\plan.md'), 'C:\\dir');
  assert.equal(fileFolder('/home/x/plan.md'), '/home/x');
});
