/**
 * Whether an OpenAI-compatible base URL names a host on this computer. The host decides this with
 * one rule, providerconfig.CompatHostOnThisComputer: by name alone, localhost or a name ending in
 * .localhost, an address in 127.0.0.0/8, or ::1. The add form needs the answer on every keystroke
 * to change its price choices, so this is a direct mirror of that rule, including how Go's net/url
 * finds the host name and how net.ParseIP reads an address. Both are tested against one table,
 * internal/providerconfig/testdata/compat_on_this_computer.json. The host repeats the rule when it
 * saves, so a disagreement can only refuse a save, never store a host without a price.
 * No imports: this file is bundled alone by the form's tests.
 */

const HOST_PUNCTUATION = `!"$&'()*+,-.:;<=>[]_~`;
const USER_PUNCTUATION = `-._:~!$&'()*+,;=%@`;
const alphanumeric = (c: string): boolean => /^[A-Za-z0-9]$/.test(c);
const hexValue = (c: string): number => /^[0-9A-Fa-f]$/.test(c) ? parseInt(c, 16) : -1;
const validOptionalPort = (port: string): boolean => port === '' || (port[0] === ':' && /^[0-9]*$/.test(port.slice(1)));

/** Go's escape check: each % is followed by two hex digits; in a host only non-ASCII bytes or %25 may be escaped. */
function escapesOK(s: string, host: boolean): boolean {
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '%') {
      if (i + 2 >= s.length || hexValue(s[i + 1]) < 0 || hexValue(s[i + 2]) < 0) return false;
      if (host && hexValue(s[i + 1]) < 8 && s.slice(i, i + 3) !== '%25') return false;
      i += 2;
    } else if (host && s.charCodeAt(i) < 0x80 && !alphanumeric(s[i]) && !HOST_PUNCTUATION.includes(s[i])) return false;
  }
  return true;
}

function userinfoOK(user: string): boolean {
  for (const c of user) if (!alphanumeric(c) && !USER_PUNCTUATION.includes(c)) return false;
  return escapesOK(user, false);
}

function parseIPv4(s: string): number[] | undefined {
  const fields: number[] = [];
  let value = 0, digits = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c >= '0' && c <= '9') {
      if (digits === 1 && value === 0) return undefined;
      value = value * 10 + Number(c); digits++;
      if (value > 255) return undefined;
    } else if (c === '.') {
      if (i === 0 || i === s.length - 1 || s[i - 1] === '.' || fields.length === 3) return undefined;
      fields.push(value); value = 0; digits = 0;
    } else return undefined;
  }
  if (fields.length < 3) return undefined;
  return [...fields, value];
}

function parseIPv6(input: string): number[] | undefined {
  if (input.includes('%')) return undefined; // a zone: net.ParseIP refuses an address that has one
  const ip: number[] = new Array<number>(16).fill(0);
  let s = input, ellipsis = -1, i = 0;
  if (s.startsWith('::')) {
    ellipsis = 0; s = s.slice(2);
    if (s === '') return ip;
  }
  while (i < 16) {
    let off = 0, acc = 0;
    for (; off < s.length && hexValue(s[off]) >= 0; off++) {
      acc = acc * 16 + hexValue(s[off]);
      if (off > 3) return undefined;
    }
    if (off === 0) return undefined;
    if (off < s.length && s[off] === '.') {
      if ((ellipsis < 0 && i !== 12) || i + 4 > 16) return undefined;
      const v4 = parseIPv4(s);
      if (v4 === undefined) return undefined;
      ip.splice(i, 4, ...v4); s = ''; i += 4;
      break;
    }
    ip[i] = acc >> 8; ip[i + 1] = acc & 0xff; i += 2;
    s = s.slice(off);
    if (s === '') break;
    if (s[0] !== ':' || s.length === 1) return undefined;
    s = s.slice(1);
    if (s[0] === ':') {
      if (ellipsis >= 0) return undefined;
      ellipsis = i; s = s.slice(1);
      if (s === '') break;
    }
  }
  if (s !== '') return undefined;
  if (i < 16) {
    if (ellipsis < 0) return undefined;
    const n = 16 - i;
    for (let j = i - 1; j >= ellipsis; j--) ip[j + n] = ip[j];
    ip.fill(0, ellipsis, ellipsis + n);
  } else if (ellipsis >= 0) return undefined;
  return ip;
}

/** netip.ParseAddr without a zone: the first '.' or ':' decides the family. */
function parseIP(s: string): { readonly bytes: readonly number[]; readonly v4: boolean } | undefined {
  for (const c of s) {
    if (c === '.') { const v4 = parseIPv4(s); return v4 && { bytes: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, ...v4], v4: true }; }
    if (c === ':') { const v6 = parseIPv6(s); return v6 && { bytes: v6, v4: false }; }
    if (c === '%') return undefined;
  }
  return undefined;
}

/** net.IP.IsLoopback: 127.0.0.0/8 (also IPv4-mapped) or ::1. */
function loopback(bytes: readonly number[]): boolean {
  const mapped = bytes.slice(0, 10).every((b) => b === 0) && bytes[10] === 0xff && bytes[11] === 0xff;
  if (mapped) return bytes[12] === 127;
  return bytes.slice(0, 15).every((b) => b === 0) && bytes[15] === 1;
}

/** url.Parse(raw).Hostname(), or undefined where Go refuses the URL or finds no host. */
function goHostname(raw: string): string | undefined {
  const hash = raw.indexOf('#');
  const whole = hash >= 0 ? raw.slice(0, hash) : raw;
  if (hash >= 0 && !escapesOK(raw.slice(hash + 1), false)) return undefined;
  for (let i = 0; i < whole.length; i++) if (whole.charCodeAt(i) < 0x20 || whole.charCodeAt(i) === 0x7f) return undefined;
  let scheme = '', rest = whole;
  for (let i = 0; i < whole.length; i++) {
    const c = whole[i];
    if (/[A-Za-z]/.test(c)) continue;
    if (/[0-9+\-.]/.test(c)) { if (i === 0) break; continue; }
    if (c === ':') {
      if (i === 0) return undefined;
      scheme = whole.slice(0, i).toLowerCase(); rest = whole.slice(i + 1);
    }
    break;
  }
  rest = rest.split('?')[0];
  if (!rest.startsWith('//') || rest.startsWith('///')) return undefined;
  const slash = rest.indexOf('/', 2);
  const authority = slash >= 0 ? rest.slice(2, slash) : rest.slice(2);
  if (slash >= 0 && !escapesOK(rest.slice(slash), false)) return undefined;
  const at = authority.lastIndexOf('@');
  if (at >= 0 && !userinfoOK(authority.slice(0, at))) return undefined;
  const host = authority.slice(at + 1);
  const open = host.lastIndexOf('[');
  if (open > 0) return undefined;
  if (open === 0) {
    const close = host.lastIndexOf(']');
    if (close < 0 || !validOptionalPort(host.slice(close + 1))) return undefined;
    const inner = host.slice(1, close);
    const address = !inner.includes('%') && escapesOK(inner, true) ? parseIP(inner) : undefined;
    return address === undefined || address.v4 ? undefined : inner;
  }
  const first = host.indexOf(':');
  if (first >= 0) {
    const last = host.lastIndexOf(':');
    if (!validOptionalPort(host.slice(scheme === 'http' || scheme === 'https' ? first : last))) return undefined;
  }
  if (!escapesOK(host, true)) return undefined;
  const colon = host.lastIndexOf(':');
  return colon >= 0 && validOptionalPort(host.slice(colon)) ? host.slice(0, colon) : host;
}

/** True when the base URL names a host on this computer (providerconfig.CompatHostOnThisComputer). */
export function compatHostOnThisComputer(baseURL: string): boolean {
  const host = goHostname(baseURL);
  if (host === undefined) return false;
  const name = host.toLowerCase().replace(/\.$/, '');
  if (name === 'localhost' || name.endsWith('.localhost')) return true;
  const address = parseIP(name);
  return address !== undefined && loopback(address.bytes);
}
