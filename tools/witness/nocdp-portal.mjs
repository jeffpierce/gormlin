import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';

export async function startWitnessFolderPortal() {
  const fixture = fileURLToPath(new URL('./extension-create', import.meta.url));
  const script = fileURLToPath(new URL('./nocdp-portal.py', import.meta.url));
  const child = spawn('/usr/bin/python3', [script, fixture], { stdio: ['ignore', 'pipe', 'inherit'] });
  await new Promise((resolve, reject) => {
    const timer = setTimeout(() => { child.kill(); reject(new Error('Witness folder portal did not start')); }, 5000);
    child.once('error', error => { clearTimeout(timer); reject(error); });
    child.once('exit', code => { clearTimeout(timer); reject(new Error('Witness folder portal exited: ' + code)); });
    child.stdout.once('data', chunk => {
      clearTimeout(timer);
      if (chunk.toString().trim() === 'ready') resolve();
      else { child.kill(); reject(new Error('Unexpected witness folder portal status')); }
    });
  });
  return { stop: () => child.kill() };
}
