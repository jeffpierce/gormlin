// What the witness MCP server returns, shared with the checks that look for it.
import zlib from 'node:zlib';

const numbered = (word, bytes) => {
  let out = '';
  for (let i = 0; out.length < bytes; i++) out += word + '-' + String(i).padStart(6, '0') + ' ';
  return out.slice(0, bytes);
};

function png(side) {
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const size = Buffer.alloc(4), sum = Buffer.alloc(4);
    size.writeUInt32BE(data.length);
    sum.writeUInt32BE(zlib.crc32(body));
    return Buffer.concat([size, body, sum]);
  };
  const head = Buffer.alloc(13);
  head.writeUInt32BE(side, 0);
  head.writeUInt32BE(side, 4);
  head.set([8, 2, 0, 0, 0], 8);
  const row = Buffer.concat([Buffer.from([0]), Buffer.alloc(side * 3, Buffer.from([220, 40, 40]))]);
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', head),
    chunk('IDAT', zlib.deflateSync(Buffer.concat(Array(side).fill(row)))), chunk('IEND', Buffer.alloc(0))]).toString('base64');
}

export const fixtures = {
  short: numbered('short', 600),
  large: numbered('large', 300000), // the host keeps 256 KiB inline
  structured: { witness: 'STRUCTURED-VALUE', count: 7, list: ['a', 'b'] },
  png: png(48),
};
