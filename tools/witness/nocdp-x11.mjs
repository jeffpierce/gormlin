import net from 'node:net';

// WSL's read-only X11 socket directory leaves Xvfb reachable over its abstract
// socket. The Go X11 client in the native picker can use a loopback display.
export async function relayWitnessDisplay(display) {
  const sockets = new Set();
  const server = net.createServer(client => {
    const target = net.createConnection({ path: '\0/tmp/.X11-unix/X' + display.slice(1) });
    for (const socket of [client, target]) {
      sockets.add(socket);
      socket.on('close', () => sockets.delete(socket));
    }
    client.on('error', () => target.destroy());
    target.on('error', () => client.destroy());
    client.on('end', () => target.end());
    target.on('end', () => client.end());
    client.pipe(target);
    target.pipe(client);
  });
  await new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  return {
    display: '127.0.0.1:' + (server.address().port - 6000),
    stop() {
      server.close();
      for (const socket of sockets) socket.destroy();
    },
  };
}
