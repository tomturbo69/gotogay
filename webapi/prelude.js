// Browser APIs implemented on top of the native functions in N.
(function (N, window) {
'use strict';
const document = window.document;
const define = (name, value) => Object.defineProperty(window, name, { value, writable: true, configurable: true, enumerable: false });
const getters = (o, g) => { for (const k in g) Object.defineProperty(o, k, { get: g[k], configurable: true, enumerable: true }); };

class DOMException extends Error {
  constructor(message = '', name = 'Error') { super(message); Object.defineProperty(this, 'name', { value: name, configurable: true }); }
  get code() { return { NotFoundError: 8, HierarchyRequestError: 3, InvalidCharacterError: 5, NotSupportedError: 9, InvalidStateError: 11, SyntaxError: 12, AbortError: 20, QuotaExceededError: 22 }[this.name] || 0; }
}
define('DOMException', DOMException);

// ---- collections
for (const C of [window.NodeList, window.HTMLCollection]) {
  const A = Array.prototype;
  Object.defineProperty(C.prototype, Symbol.iterator, { value: A[Symbol.iterator], writable: true, configurable: true });
}
for (const k of ['forEach', 'keys', 'values', 'entries'])
  Object.defineProperty(window.NodeList.prototype, k, { value: Array.prototype[k], writable: true, configurable: true });
const tokens = window.DOMTokenList.prototype, listOf = tokens._list;
delete tokens._list;
for (const k of ['forEach', 'keys', 'values', 'entries'])
  Object.defineProperty(tokens, k, { value(...a) { return listOf.call(this)[k](...a); }, writable: true, configurable: true });
Object.defineProperty(tokens, Symbol.iterator, { value() { return listOf.call(this).values(); }, writable: true, configurable: true });

// ---- console
const inspect = (v, depth = 0, seen = []) => {
  if (typeof v === 'string') return depth ? JSON.stringify(v) : v;
  if (typeof v === 'function') return /^class\b/.test(Function.prototype.toString.call(v)) ? `class ${v.name}` : `function ${v.name || '(anonymous)'}`;
  if (typeof v === 'symbol') return v.toString();
  if (typeof v !== 'object' || v === null) return Object.is(v, -0) ? '-0' : String(v);
  if (v instanceof Error) return N.stack(v);
  if (seen.includes(v)) return '[Circular]';
  if (v instanceof Node) {
    if (v.nodeType === 1) { const h = v.cloneNode(false).outerHTML; return h.length > 200 ? h.slice(0, 200) + '…' : h; }
    return v.nodeName + (v.nodeType === 3 ? ' ' + JSON.stringify(v.data) : '');
  }
  if (v instanceof Date) return isNaN(v) ? 'Invalid Date' : v.toISOString();
  if (v instanceof RegExp) return String(v);
  seen = [...seen, v];
  const name = v.constructor && v.constructor.name;
  if (depth > 2) return Array.isArray(v) ? `Array(${v.length})` : name || 'Object';
  const each = (l, f, open, close) => {
    const out = [];
    for (const x of l) { if (out.length === 100) { out.push('…'); break; } out.push(f(x)); }
    const s = out.join(', ');
    return s ? s.length > 100 && depth === 0 && out.length > 1 ? `${open}\n  ${out.join(',\n  ')}\n${close}` : `${open} ${s} ${close}` : open + close;
  };
  const sub = x => inspect(x, depth + 1, seen);
  if (Array.isArray(v) || ArrayBuffer.isView(v) || v instanceof NodeList || v instanceof HTMLCollection)
    return (Array.isArray(v) ? '' : name + ' ') + each(v, sub, '[', ']');
  if (v instanceof Map) return `Map(${v.size}) ` + each(v, ([k, x]) => sub(k) + ' => ' + sub(x), '{', '}');
  if (v instanceof Set) return `Set(${v.size}) ` + each(v, sub, '{', '}');
  if (v instanceof Promise) return 'Promise {}';
  if (v instanceof Event) return `${name} { type: ${JSON.stringify(v.type)} }`;
  const prefix = name && name !== 'Object' ? name + ' ' : '';
  return prefix + each(Object.keys(v), k => {
    const d = Object.getOwnPropertyDescriptor(v, k);
    return (/^[\w$]+$/.test(k) ? k : JSON.stringify(k)) + ': ' + (d && d.get ? '[Getter]' : sub(v[k]));
  }, '{', '}');
};
const format = a => {
  if (typeof a[0] === 'string' && a.length > 1 && /%[sdifoOc]/.test(a[0])) {
    let i = 1;
    const s = a[0].replace(/%([sdifoOc%])/g, (m, c) => {
      if (c === '%') return '%';
      if (i >= a.length) return m;
      const v = a[i++];
      return c === 's' ? String(v) : c === 'd' || c === 'i' ? String(parseInt(v)) : c === 'f' ? String(parseFloat(v)) : c === 'c' ? '' : inspect(v, 1);
    });
    a = [s, ...a.slice(i)];
  }
  return a.map(v => inspect(v)).join(' ');
};
let indent = '';
const counts = {}, times = {};
const print = (level, a) => N.log(level, indent + format(a).replaceAll('\n', '\n' + indent));
define('console', {
  log(...a) { print('log', a); }, info(...a) { print('info', a); }, debug(...a) { print('debug', a); },
  warn(...a) { print('warn', a); }, error(...a) { print('error', a); }, dir(v) { print('log', [v]); }, dirxml(...a) { print('log', a); },
  table(v) { print('log', [v]); },
  trace(...a) { print('log', ['Trace:', ...a, '\n' + new Error().stack.split('\n').slice(2).join('\n')]); },
  assert(ok, ...a) { if (!ok) print('error', ['Assertion failed' + (a.length ? ':' : ''), ...a]); },
  group(...a) { if (a.length) print('log', a); indent += '  '; }, groupCollapsed(...a) { this.group(...a); }, groupEnd() { indent = indent.slice(2); },
  count(k = 'default') { counts[k] = (counts[k] || 0) + 1; print('log', [`${k}: ${counts[k]}`]); }, countReset(k = 'default') { counts[k] = 0; },
  time(k = 'default') { times[k] = N.now(); }, timeLog(k = 'default', ...a) { print('log', [`${k}: ${(N.now() - times[k]).toFixed(3)} ms`, ...a]); },
  timeEnd(k = 'default') { if (k in times) { print('log', [`${k}: ${(N.now() - times[k]).toFixed(3)} ms`]); delete times[k]; } },
  clear() {},
});

// ---- URL
const enc = s => encodeURIComponent(s).replace(/%20/g, '+').replace(/[!'()~]/g, c => '%' + c.charCodeAt(0).toString(16).toUpperCase());
const dec = s => { s = s.replace(/\+/g, ' '); try { return decodeURIComponent(s); } catch { return s; } };
const changed = Symbol('changed');
class URLSearchParams {
  #l = [];
  constructor(init = '') {
    if (init instanceof URLSearchParams) this.#l = [...init].map(e => [...e]);
    else if (init && typeof init === 'object') {
      if (typeof init[Symbol.iterator] === 'function') for (const [k, v] of init) this.append(k, v);
      else for (const k of Object.keys(init)) this.append(k, init[k]);
    } else for (const p of String(init).replace(/^\?/, '').split('&')) {
      if (!p) continue;
      const i = p.indexOf('=');
      this.#l.push(i < 0 ? [dec(p), ''] : [dec(p.slice(0, i)), dec(p.slice(i + 1))]);
    }
  }
  #done() { if (this[changed]) this[changed](); }
  get size() { return this.#l.length; }
  append(k, v) { this.#l.push([String(k), String(v)]); this.#done(); }
  delete(k, v) { this.#l = this.#l.filter(e => e[0] !== String(k) || v !== undefined && e[1] !== String(v)); this.#done(); }
  get(k) { const e = this.#l.find(e => e[0] === String(k)); return e ? e[1] : null; }
  getAll(k) { return this.#l.filter(e => e[0] === String(k)).map(e => e[1]); }
  has(k, v) { return this.#l.some(e => e[0] === String(k) && (v === undefined || e[1] === String(v))); }
  set(k, v) {
    k = String(k);
    const i = this.#l.findIndex(e => e[0] === k);
    if (i < 0) this.#l.push([k, String(v)]);
    else { this.#l[i][1] = String(v); this.#l = this.#l.filter((e, j) => j <= i || e[0] !== k); }
    this.#done();
  }
  sort() { this.#l.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); this.#done(); }
  forEach(f, t) { for (const [k, v] of this.#l) f.call(t, v, k, this); }
  *entries() { for (const e of this.#l) yield [...e]; }
  *keys() { for (const e of this.#l) yield e[0]; }
  *values() { for (const e of this.#l) yield e[1]; }
  [Symbol.iterator]() { return this.entries(); }
  toString() { return this.#l.map(e => enc(e[0]) + '=' + enc(e[1])).join('&'); }
}
define('URLSearchParams', URLSearchParams);

class URL {
  #p; #q;
  constructor(url, base) {
    this.#p = N.parseURL(String(url), base === undefined ? undefined : String(base));
    if (!this.#p) throw new TypeError(`Invalid URL: ${url}`);
  }
  static canParse(u, b) { return N.parseURL(String(u), b === undefined ? undefined : String(b)) !== null; }
  static parse(u, b) { try { return new URL(u, b); } catch { return null; } }
  static createObjectURL() { throw new DOMException('Object URLs are not supported.', 'NotSupportedError'); }
  static revokeObjectURL() {}
  #set(i, v) { const p = [...this.#p]; p[i] = v; const n = N.parseURL(join(p)); if (n) this.#p = n; }
  get href() { return join(this.#p); }
  set href(v) { const p = N.parseURL(String(v)); if (!p) throw new TypeError('Invalid URL'); this.#p = p; this.#q = undefined; }
  get protocol() { return this.#p[0]; } set protocol(v) { this.#set(0, String(v).replace(/:.*$/, '') + ':'); }
  get username() { return this.#p[1]; } set username(v) { this.#set(1, encodeURIComponent(v)); }
  get password() { return this.#p[2]; } set password(v) { this.#set(2, encodeURIComponent(v)); }
  get hostname() { return this.#p[3]; } set hostname(v) { this.#set(3, String(v)); }
  get port() { return this.#p[4]; } set port(v) { this.#set(4, String(v)); }
  get host() { return this.#p[3] + (this.#p[4] && ':' + this.#p[4]); }
  set host(v) { const [h, p = ''] = String(v).split(':'); this.#set(3, h); this.#set(4, p); }
  get pathname() { return this.#p[5]; } set pathname(v) { v = String(v); this.#set(5, v.startsWith('/') ? v : '/' + v); }
  get search() { return this.#p[6]; }
  set search(v) { v = String(v).replace(/^\?/, ''); this.#set(6, v && '?' + v); this.#q = undefined; }
  get hash() { return this.#p[7]; } set hash(v) { v = String(v).replace(/^#/, ''); this.#set(7, v && '#' + v); }
  get origin() { return this.#p[8]; }
  get searchParams() {
    if (!this.#q) {
      this.#q = new URLSearchParams(this.#p[6]);
      Object.defineProperty(this.#q, changed, { value: () => { const s = this.#q.toString(); this.#set(6, s && '?' + s); } });
    }
    return this.#q;
  }
  toString() { return this.href; }
  toJSON() { return this.href; }
}
const join = p => {
  const auth = p[1] ? p[1] + (p[2] && ':' + p[2]) + '@' : '';
  const slashes = p[3] || p[0] === 'file:' ? '//' + auth + (p[3].includes(':') ? `[${p[3]}]` : p[3]) + (p[4] && ':' + p[4]) : '';
  return p[0] + slashes + p[5] + p[6] + p[7];
};
define('URL', URL); define('webkitURL', URL);

const parts = ['protocol', 'hostname', 'port', 'host', 'pathname', 'search', 'hash'];
class Location { constructor() {} }
const location = new Location();
for (const k of [...parts, 'href', 'origin'])
  Object.defineProperty(location, k, { enumerable: true, configurable: true,
    get() { return k === 'href' ? N.location() : (URL.parse(N.location()) || {})[k] || ''; },
    set: k === 'origin' ? undefined : v => { if (k === 'href') return N.navigate(String(v)); const u = new URL(N.location()); u[k] = v; N.navigate(u.href); } });
Object.assign(Location.prototype, { assign(u) { N.navigate(String(u)); }, replace(u) { N.navigate(String(u), true); }, reload() { N.reload(); }, toString() { return this.href; } });
for (const o of [window, document])
  Object.defineProperty(o, 'location', { get: () => location, set: v => N.navigate(String(v)), configurable: false, enumerable: true });
define('Location', Location);
getters(window, { origin: () => location.origin });
getters(document, { domain: () => location.hostname });
for (const T of ['HTMLAnchorElement', 'HTMLAreaElement']) {
  const p = window[T].prototype;
  const url = a => a.hasAttribute('href') ? URL.parse(a.getAttribute('href'), a.baseURI) : null;
  for (const k of [...parts, 'origin'])
    Object.defineProperty(p, k, { get() { const u = url(this); return u ? u[k] : ''; }, set(v) { const u = url(this); if (u) { u[k] = v; this.setAttribute('href', u.href); } }, configurable: true, enumerable: true });
  Object.defineProperty(p, 'href', { get() { const u = url(this); return u ? u.href : this.getAttribute('href') || ''; }, set(v) { this.setAttribute('href', v); }, configurable: true, enumerable: true });
  Object.defineProperty(p, 'toString', { value() { return this.href; }, writable: true, configurable: true });
  Object.defineProperty(p, 'text', { get() { return this.textContent; }, set(v) { this.textContent = v; }, configurable: true });
}

class History {
  get length() { return N.history()[0]; } get state() { return N.history()[1]; }
  get scrollRestoration() { return 'auto'; } set scrollRestoration(v) {}
  back() { N.traverse(-1); } forward() { N.traverse(1); } go(n = 0) { n ? N.traverse(n) : N.reload(); }
  pushState(s, _, u) { N.pushState(structuredClone(s), u, false); } replaceState(s, _, u) { N.pushState(structuredClone(s), u, true); }
}
define('history', new History()); define('History', History);

define('navigator', {
  userAgent: `Mozilla/5.0 (${N.platform}) Gotogay/0.1`, appName: 'Netscape', appVersion: '5.0', product: 'Gecko', vendor: '', platform: N.platform,
  language: 'en-US', languages: Object.freeze(['en-US', 'en']), onLine: true, cookieEnabled: true, hardwareConcurrency: 4, maxTouchPoints: 0, webdriver: false,
  clipboard: { readText: async () => N.clipboard(), writeText: async s => { N.clipboard(String(s)); } },
  sendBeacon(u, b) { fetch(u, { method: 'POST', body: b }).catch(() => {}); return true; },
});
getters(window, { screen: () => ({ width: innerWidth, height: innerHeight, availWidth: innerWidth, availHeight: innerHeight, colorDepth: 24, pixelDepth: 24 }) });
define('performance', Object.assign(new EventTarget(), { now: N.now, timeOrigin: Date.now() - N.now(), mark() {}, measure() {}, clearMarks() {}, clearMeasures() {}, getEntries: () => [], getEntriesByType: () => [], getEntriesByName: () => [] }));
define('crypto', {
  getRandomValues(a) { return N.random(a); },
  randomUUID() {
    const b = N.random(new Uint8Array(16)); b[6] = b[6] & 15 | 64; b[8] = b[8] & 63 | 128;
    return [...b].map((x, i) => (i === 4 || i === 6 || i === 8 || i === 10 ? '-' : '') + x.toString(16).padStart(2, '0')).join('');
  },
});
define('CSS', { supports: (p, v) => v === undefined ? /^\s*\(?\s*([\w-]+)\s*:\s*(.+?)\)?\s*$/.test(p) && N.supports(RegExp.$1 || p.split(':')[0].replace(/[(\s]/g, ''), p.slice(p.indexOf(':') + 1).replace(/\)\s*$/, '')) : N.supports(p, v),
  escape: s => String(s).replace(/[^\w\u0080-\uffff-]/g, c => '\\' + c).replace(/^(-?)(\d)/, (m, d, n) => d + '\\3' + n + ' ') });
define('getSelection', () => ({ rangeCount: 0, isCollapsed: true, type: 'None', anchorNode: null, focusNode: null, toString: () => '', removeAllRanges() {}, addRange() {} }));
document.getSelection = window.getSelection;

// ---- geometry
class DOMRectReadOnly {
  constructor(x = 0, y = 0, width = 0, height = 0) { this.x = x; this.y = y; this.width = width; this.height = height; }
  get left() { return Math.min(this.x, this.x + this.width); } get right() { return Math.max(this.x, this.x + this.width); }
  get top() { return Math.min(this.y, this.y + this.height); } get bottom() { return Math.max(this.y, this.y + this.height); }
  toJSON() { const { x, y, width, height, left, top, right, bottom } = this; return { x, y, width, height, left, top, right, bottom }; }
}
class DOMRect extends DOMRectReadOnly {}
define('DOMRectReadOnly', DOMRectReadOnly); define('DOMRect', DOMRect);

// ---- abort
const abort = Symbol('abort');
class AbortSignal extends EventTarget {
  aborted = false; reason = undefined;
  throwIfAborted() { if (this.aborted) throw this.reason; }
  [abort](reason = new DOMException('The operation was aborted.', 'AbortError')) {
    if (this.aborted) return;
    this.aborted = true; this.reason = reason;
    this.dispatchEvent(new Event('abort'));
  }
  static abort(r) { const s = new AbortSignal(); s[abort](r); return s; }
  static timeout(ms) { const s = new AbortSignal(); setTimeout(() => s[abort](new DOMException('The operation timed out.', 'TimeoutError')), ms); return s; }
  static any(l) { const s = new AbortSignal(); for (const x of l) { if (x.aborted) { s[abort](x.reason); break; } x.addEventListener('abort', () => s[abort](x.reason)); } return s; }
}
N.handlers(AbortSignal.prototype, 'abort');
class AbortController { signal = new AbortSignal(); abort(r) { this.signal[abort](r); } }
define('AbortSignal', AbortSignal); define('AbortController', AbortController);

// ---- bodies
class TextEncoder { get encoding() { return 'utf-8'; } encode(s = '') { return new Uint8Array(N.encode(String(s))); } }
class TextDecoder {
  constructor(l = 'utf-8') { if (!/^utf-?8$/i.test(l)) throw new RangeError(`The encoding '${l}' is not supported.`); }
  get encoding() { return 'utf-8'; }
  decode(b) { return b === undefined ? '' : N.decode(b).replace(/^\ufeff/, ''); }
}
define('TextEncoder', TextEncoder); define('TextDecoder', TextDecoder);
const bytes = v => new Uint8Array(v instanceof ArrayBuffer ? v : v.buffer.slice(v.byteOffset, v.byteOffset + v.byteLength));
const concat = l => { const out = new Uint8Array(l.reduce((n, x) => n + x.length, 0)); let i = 0; for (const x of l) { out.set(x, i); i += x.length; } return out; };
class Blob {
  #b;
  constructor(p = [], o = {}) {
    this.#b = concat(p.map(x => x instanceof Blob ? x.#b : x instanceof ArrayBuffer || ArrayBuffer.isView(x) ? bytes(x) : new TextEncoder().encode(x)));
    this.type = String(o.type || '').toLowerCase();
  }
  get size() { return this.#b.length; }
  slice(a, b, type) { return new Blob([this.#b.slice(a, b)], { type }); }
  async arrayBuffer() { return this.#b.slice().buffer; } async bytes() { return this.#b.slice(); } async text() { return N.decode(this.#b); }
}
class File extends Blob { constructor(p, name, o = {}) { super(p, o); this.name = String(name); this.lastModified = o.lastModified || Date.now(); } }
define('Blob', Blob); define('File', File);
class FileReader extends EventTarget {
  readyState = 0; result = null; error = null;
  #run(b, f) {
    this.readyState = 1;
    b.arrayBuffer().then(a => setTimeout(() => { this.readyState = 2; this.result = f(a); for (const t of ['load', 'loadend']) this.dispatchEvent(new ProgressEvent(t)); }));
  }
  readAsText(b) { this.#run(b, a => N.decode(a)); } readAsArrayBuffer(b) { this.#run(b, a => a); }
  readAsDataURL(b) { this.#run(b, a => `data:${b.type || 'application/octet-stream'};base64,` + btoa(Array.from(new Uint8Array(a), c => String.fromCharCode(c)).join(''))); }
  abort() {}
}
N.handlers(FileReader.prototype, 'load loadend loadstart error progress abort');
define('FileReader', FileReader);
class FormData {
  #l = [];
  constructor(form, submitter) { if (form !== undefined) this.#l = N.entries(form, submitter); }
  append(k, v, name) { this.#l.push([String(k), v instanceof Blob ? v : String(v)]); }
  delete(k) { this.#l = this.#l.filter(e => e[0] !== String(k)); }
  get(k) { const e = this.#l.find(e => e[0] === String(k)); return e ? e[1] : null; }
  getAll(k) { return this.#l.filter(e => e[0] === String(k)).map(e => e[1]); }
  has(k) { return this.#l.some(e => e[0] === String(k)); }
  set(k, v) { const i = this.#l.findIndex(e => e[0] === String(k)); if (i < 0) return this.append(k, v); this.#l[i] = [String(k), v instanceof Blob ? v : String(v)]; this.#l = this.#l.filter((e, j) => j <= i || e[0] !== String(k)); }
  forEach(f, t) { for (const [k, v] of this.#l) f.call(t, v, k, this); }
  *entries() { for (const e of this.#l) yield [...e]; } *keys() { for (const e of this.#l) yield e[0]; } *values() { for (const e of this.#l) yield e[1]; }
  [Symbol.iterator]() { return this.entries(); }
}
define('FormData', FormData);
class Headers {
  #m = new Map();
  constructor(i) { if (i) for (const [k, v] of typeof i[Symbol.iterator] === 'function' ? i : Object.entries(i)) this.append(k, v); }
  #k(k) { k = String(k).toLowerCase(); if (!/^[!#$%&'*+.^_`|~0-9a-z-]+$/.test(k)) throw new TypeError(`Invalid header name '${k}'`); return k; }
  append(k, v) { k = this.#k(k); v = String(v).trim(); if (/[\r\n\0]/.test(v)) throw new TypeError('Invalid header value'); this.#m.set(k, this.#m.has(k) ? this.#m.get(k) + ', ' + v : v); }
  set(k, v) { this.#m.delete(this.#k(k)); this.append(k, v); }
  get(k) { k = this.#k(k); return this.#m.has(k) ? this.#m.get(k) : null; } has(k) { return this.#m.has(this.#k(k)); } delete(k) { this.#m.delete(this.#k(k)); }
  forEach(f, t) { for (const [k, v] of this) f.call(t, v, k, this); }
  *entries() { for (const k of [...this.#m.keys()].sort()) yield [k, this.#m.get(k)]; }
  *keys() { for (const [k] of this) yield k; } *values() { for (const [, v] of this) yield v; }
  [Symbol.iterator]() { return this.entries(); }
}
define('Headers', Headers);
const encodeBody = async b => { // [bytes, content type]
  if (b === undefined || b === null) return [null, null];
  if (b instanceof Blob) return [await b.bytes(), b.type || null];
  if (b instanceof ArrayBuffer || ArrayBuffer.isView(b)) return [bytes(b), null];
  const e = new TextEncoder();
  if (b instanceof URLSearchParams) return [e.encode(b.toString()), 'application/x-www-form-urlencoded;charset=UTF-8'];
  if (b instanceof FormData) {
    const mark = '----form' + crypto.randomUUID(), out = [], q = s => s.replace(/"/g, '%22').replace(/\r?\n/g, '%0D%0A');
    for (const [k, v] of b) {
      const file = v instanceof Blob;
      out.push(e.encode(`--${mark}\r\nContent-Disposition: form-data; name="${q(k)}"${file ? `; filename="${q(v.name || 'blob')}"\r\nContent-Type: ${v.type || 'application/octet-stream'}` : ''}\r\n\r\n`), file ? await v.bytes() : e.encode(v), e.encode('\r\n'));
    }
    out.push(e.encode(`--${mark}--\r\n`));
    return [concat(out), 'multipart/form-data; boundary=' + mark];
  }
  return [e.encode(String(b)), 'text/plain;charset=UTF-8'];
};
class Body {
  _body = null; bodyUsed = false;
  get body() { return null; }
  async #read() { if (this.bodyUsed) throw new TypeError('The body has already been read.'); this.bodyUsed = true; return (await encodeBody(this._body))[0] || new Uint8Array(0); }
  async bytes() { return this.#read(); } async arrayBuffer() { return (await this.#read()).slice().buffer; }
  async text() { return N.decode(await this.#read()).replace(/^\ufeff/, ''); } async json() { return JSON.parse(await this.text()); }
  async blob() { return new Blob([await this.#read()], { type: this.headers.get('content-type') || '' }); }
  async formData() { const f = new FormData(); for (const [k, v] of new URLSearchParams(await this.text())) f.append(k, v); return f; }
}
const hideBody = o => Object.defineProperty(o, '_body', { enumerable: false });
class Request extends Body {
  constructor(input, o = {}) {
    super(); hideBody(this);
    const r = input instanceof Request ? input : null;
    this.url = r ? r.url : new URL(input, N.base()).href;
    this.method = (o.method || (r ? r.method : 'GET')).toUpperCase();
    if (/^(GET|HEAD)$/.test(this.method) && o.body != null) throw new TypeError('Request with GET/HEAD method cannot have body.');
    this.headers = new Headers(o.headers || (r ? r.headers : undefined)); this.signal = o.signal || (r ? r.signal : new AbortSignal());
    this.redirect = o.redirect || (r ? r.redirect : 'follow'); this.mode = o.mode || 'cors'; this.credentials = o.credentials || 'same-origin'; this.cache = o.cache || 'default';
    this._body = o.body !== undefined ? o.body : r ? r._body : null;
  }
  clone() { return new Request(this); }
}
class Response extends Body {
  constructor(body = null, o = {}) {
    super(); hideBody(this);
    this._body = body; this.status = o.status === undefined ? 200 : o.status; this.statusText = o.statusText || '';
    this.headers = new Headers(o.headers); this.url = ''; this.redirected = false; this.type = 'default';
    if (typeof body === 'string' && !this.headers.has('content-type')) this.headers.set('content-type', 'text/plain;charset=UTF-8');
  }
  get ok() { return this.status >= 200 && this.status < 300; }
  clone() { if (this.bodyUsed) throw new TypeError('The body has already been read.'); const r = new Response(this._body, this); r.url = this.url; return r; }
  static json(v, o = {}) { const h = new Headers(o.headers); if (!h.has('content-type')) h.set('content-type', 'application/json'); return new Response(JSON.stringify(v), { ...o, headers: h }); }
  static error() { const r = new Response(null, { status: 0 }); r.type = 'error'; return r; }
}
define('Request', Request); define('Response', Response);
define('fetch', async (input, init) => {
  const r = new Request(input, init);
  r.signal.throwIfAborted();
  const [body, type] = await encodeBody(r._body);
  if (type && !r.headers.has('content-type')) r.headers.set('content-type', type);
  r.signal.throwIfAborted();
  return new Promise((ok, fail) => {
    const cancel = N.fetch(r.url, r.method, [...r.headers], body, r.redirect === 'manual', (err, status, statusText, headers, data, url, redirected) => {
      if (r.signal.aborted) return;
      if (err !== null) return fail(new TypeError('Failed to fetch: ' + err));
      if (r.redirect === 'error' && redirected) return fail(new TypeError('Failed to fetch: unexpected redirect'));
      const res = new Response(data, { status, statusText, headers });
      res.url = url; res.redirected = redirected; res.type = 'basic';
      ok(res);
    });
    r.signal.addEventListener('abort', () => { cancel(); fail(r.signal.reason); });
  });
});

class XMLHttpRequest extends EventTarget {
  readyState = 0; status = 0; statusText = ''; responseType = ''; response = null; responseURL = ''; timeout = 0; withCredentials = false; upload = new EventTarget();
  #r; #h; #res; #cancel; #id = 0;
  open(method, url, async = true) {
    if (!async) throw new DOMException('Synchronous requests are not supported.', 'NotSupportedError');
    this.abort(); this.#r = [String(method).toUpperCase(), new URL(url, N.base()).href]; this.#h = new Headers(); this.#res = null; this.status = 0; this.#state(1);
  }
  #state(n) { this.readyState = n; this.dispatchEvent(new Event('readystatechange')); }
  #end(type) { for (const t of [type, 'loadend']) this.dispatchEvent(new ProgressEvent(t)); }
  setRequestHeader(k, v) { if (this.readyState !== 1) throw new DOMException('The request is not open.', 'InvalidStateError'); this.#h.append(k, v); }
  getResponseHeader(k) { return this.#res ? this.#res.get(k) : null; }
  getAllResponseHeaders() { return this.#res ? [...this.#res].map(([k, v]) => `${k}: ${v}\r\n`).join('') : ''; }
  overrideMimeType() {}
  get responseText() { return typeof this.response === 'string' ? this.response : ''; }
  get responseXML() { return null; }
  async send(b) {
    if (this.readyState !== 1) throw new DOMException('The request is not open.', 'InvalidStateError');
    const id = ++this.#id, live = () => id === this.#id;
    const [method, url] = this.#r, [body, type] = /^(GET|HEAD)$/.test(method) ? [null, null] : await encodeBody(b);
    if (!live()) return;
    if (type && !this.#h.has('content-type')) this.#h.set('content-type', type);
    let timer = 0;
    this.#cancel = N.fetch(url, method, [...this.#h], body, false, (err, status, text, headers, data, finalURL) => {
      clearTimeout(timer);
      if (!live()) return;
      if (err !== null) { this.#state(4); this.#end('error'); return; }
      this.status = status; this.statusText = text; this.responseURL = finalURL; this.#res = new Headers(headers);
      this.#state(2); this.#state(3);
      switch (this.responseType) {
        case 'arraybuffer': this.response = data; break;
        case 'blob': this.response = new Blob([data], { type: this.#res.get('content-type') || '' }); break;
        case 'json': try { this.response = JSON.parse(N.decode(data)); } catch { this.response = null; } break;
        default: this.response = N.decode(data);
      }
      this.#state(4); this.#end('load');
    });
    if (this.timeout > 0) timer = setTimeout(() => { if (live()) { this.#stop(); this.#state(4); this.#end('timeout'); } }, this.timeout);
  }
  #stop() { this.#id++; if (this.#cancel) this.#cancel(); this.#cancel = null; }
  abort() { const busy = this.#cancel && this.readyState < 4; this.#stop(); if (busy) { this.#state(4); this.#end('abort'); this.readyState = 0; } }
}
for (const [i, k] of ['UNSENT', 'OPENED', 'HEADERS_RECEIVED', 'LOADING', 'DONE'].entries()) XMLHttpRequest[k] = XMLHttpRequest.prototype[k] = i;
N.handlers(XMLHttpRequest.prototype, 'readystatechange load loadstart loadend error abort progress timeout');
define('XMLHttpRequest', XMLHttpRequest);

// ---- observers and media queries
const sizes = new Set(), views = new Set();
class ResizeObserver {
  #f; #m = new Map();
  constructor(f) { this.#f = f; }
  observe(e) { if (!this.#m.size) { sizes.add(this); N.watch(1); } this.#m.set(e, null); N.watch(0); }
  unobserve(e) { if (this.#m.delete(e) && !this.#m.size) { sizes.delete(this); N.watch(-1); } }
  disconnect() { if (this.#m.size) { this.#m.clear(); sizes.delete(this); N.watch(-1); } }
  _check() {
    const l = [];
    for (const [e, old] of this.#m) {
      const s = getComputedStyle(e), p = k => parseFloat(s[k]) || 0, border = s.boxSizing === 'border-box';
      const px = p('paddingLeft') + p('paddingRight'), py = p('paddingTop') + p('paddingBottom');
      const w = Math.max(0, e.clientWidth - px), h = Math.max(0, e.clientHeight - py);
      if (old && old[0] === w && old[1] === h) continue;
      this.#m.set(e, [w, h]);
      const box = [{ inlineSize: w, blockSize: h }];
      l.push({ target: e, contentRect: new DOMRect(p('paddingLeft'), p('paddingTop'), w, h), contentBoxSize: box, borderBoxSize: [{ inlineSize: e.offsetWidth, blockSize: e.offsetHeight }], devicePixelContentBoxSize: box });
    }
    if (l.length) this.#f.call(this, l, this);
  }
}
class IntersectionObserver {
  #f; #m = new Map(); #margin;
  constructor(f, o = {}) {
    this.#f = f; this.root = o.root || null; this.rootMargin = o.rootMargin || '0px';
    this.thresholds = [].concat(o.threshold === undefined ? 0 : o.threshold).map(Number).sort((a, b) => a - b);
    const m = this.rootMargin.split(/\s+/); this.#margin = [m[0], m[1] || m[0], m[2] || m[0], m[3] || m[1] || m[0]];
  }
  observe(e) { if (!this.#m.size) { views.add(this); N.watch(1); } if (!this.#m.has(e)) this.#m.set(e, -1); N.watch(0); }
  unobserve(e) { if (this.#m.delete(e) && !this.#m.size) { views.delete(this); N.watch(-1); } }
  disconnect() { if (this.#m.size) { this.#m.clear(); views.delete(this); N.watch(-1); } }
  takeRecords() { return []; }
  _check() {
    const r = this.root && this.root.getBoundingClientRect ? this.root.getBoundingClientRect() : new DOMRect(0, 0, innerWidth, innerHeight);
    const m = this.#margin.map((v, i) => (parseFloat(v) || 0) * (v.endsWith('%') ? (i % 2 ? r.width : r.height) / 100 : 1));
    const root = new DOMRect(r.x - m[3], r.y - m[0], r.width + m[1] + m[3], r.height + m[0] + m[2]), l = [];
    for (const [e, old] of this.#m) {
      const b = e.getBoundingClientRect(), x = Math.max(b.left, root.left), y = Math.max(b.top, root.top), x2 = Math.min(b.right, root.right), y2 = Math.min(b.bottom, root.bottom);
      const hit = x2 >= x && y2 >= y && e.isConnected && e.getClientRects().length > 0, area = b.width * b.height;
      const ratio = !hit ? 0 : area ? (x2 - x) * (y2 - y) / area : 1;
      const now = hit ? 1 + this.thresholds.filter(t => ratio >= t).length : 0;
      if (now === old) continue;
      this.#m.set(e, now);
      l.push({ target: e, isIntersecting: now > (this.thresholds[0] > 0 ? 1 : 0), intersectionRatio: ratio, boundingClientRect: b, rootBounds: root, intersectionRect: hit ? new DOMRect(x, y, x2 - x, y2 - y) : new DOMRect(), time: N.now() });
    }
    if (l.length) this.#f.call(this, l, this);
  }
}
define('ResizeObserver', ResizeObserver); define('IntersectionObserver', IntersectionObserver);
N.afterLayout = () => { for (const s of [sizes, views]) for (const o of [...s]) try { o._check(); } catch (e) { console.error(e); } };

const queries = new Set();
class MediaQueryList extends EventTarget {
  constructor(q) { super(); this.media = q; this.last = N.media(q); }
  get matches() { return N.media(this.media); }
  addListener(f) { this.addEventListener('change', f); } removeListener(f) { this.removeEventListener('change', f); }
  addEventListener(...a) { queries.add(this); super.addEventListener(...a); }
}
N.handlers(MediaQueryList.prototype, 'change');
define('matchMedia', q => { const m = new MediaQueryList(String(q)); queries.add(m); return m; });
window.addEventListener('resize', () => { for (const m of queries) if (m.matches !== m.last) { m.last = m.matches; m.dispatchEvent(N.trusted('MediaQueryListEvent', 'change', { matches: m.last, media: m.media })); } });

// ---- miscellaneous
define('structuredClone', v => {
  const seen = new Map();
  const copy = v => {
    if (typeof v === 'function' || typeof v === 'symbol') throw new DOMException(`${String(v).slice(0, 40)} could not be cloned.`, 'DataCloneError');
    if (typeof v !== 'object' || v === null) return v;
    if (seen.has(v)) return seen.get(v);
    const put = o => (seen.set(v, o), o);
    if (v instanceof Node || v instanceof EventTarget) throw new DOMException('The object could not be cloned.', 'DataCloneError');
    if (Array.isArray(v)) { const o = put(new Array(v.length)); for (const k of Object.keys(v)) o[k] = copy(v[k]); return o; }
    if (v instanceof Date) return put(new Date(v)); if (v instanceof RegExp) return put(new RegExp(v.source, v.flags));
    if (v instanceof Map) { const o = put(new Map()); for (const [k, x] of v) o.set(copy(k), copy(x)); return o; }
    if (v instanceof Set) { const o = put(new Set()); for (const x of v) o.add(copy(x)); return o; }
    if (v instanceof ArrayBuffer) return put(v.slice(0)); if (ArrayBuffer.isView(v)) return put(v.slice());
    if (v instanceof Error) { const o = put(new (window[v.name] || Error)(v.message)); o.stack = v.stack; return o; }
    if (v instanceof Blob) return v;
    const o = put({}); for (const k of Object.keys(v)) o[k] = copy(v[k]); return o;
  };
  return copy(v);
});
define('Image', function Image(w, h) { const i = document.createElement('img'); if (w !== undefined) i.width = w; if (h !== undefined) i.height = h; return i; });
define('Option', function Option(text = '', value, selected) { const o = document.createElement('option'); o.text = text; if (value !== undefined) o.value = value; if (selected) o.setAttribute('selected', ''); return o; });
define('DOMParser', class DOMParser { parseFromString(s) { return N.parseHTML(String(s)); } });
define('XMLSerializer', class XMLSerializer { serializeToString(n) { return n.outerHTML === undefined ? n.documentElement ? n.documentElement.outerHTML : n.textContent : n.outerHTML; } });
document.implementation = { createHTMLDocument(t = '') { const d = N.parseHTML('<!doctype html><title></title>'); d.title = t; return d; }, hasFeature: () => true };
document.fonts = { ready: Promise.resolve(), status: 'loaded', check: () => true, load: async () => [], addEventListener() {}, removeEventListener() {} };
define('requestIdleCallback', (f, o) => setTimeout(() => f({ didTimeout: false, timeRemaining: () => 10 }), 1)); define('cancelIdleCallback', clearTimeout);
class MessagePort extends EventTarget {
  postMessage(v) { v = structuredClone(v); N.post(() => this.other.dispatchEvent(N.trusted('MessageEvent', 'message', { data: v }))); } start() {} close() {}
}
N.handlers(MessagePort.prototype, 'message');
define('MessageChannel', class MessageChannel { constructor() { this.port1 = new MessagePort(); this.port2 = new MessagePort(); this.port1.other = this.port2; this.port2.other = this.port1; } });
define('MessagePort', MessagePort);
define('postMessage', v => { v = structuredClone(v); N.post(() => window.dispatchEvent(N.trusted('MessageEvent', 'message', { data: v, origin: location.origin, source: window }))); });
define('NodeFilter', { SHOW_ALL: 0xffffffff, SHOW_ELEMENT: 1, SHOW_TEXT: 4, SHOW_COMMENT: 128, FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3 });
class TreeWalker {
  constructor(root, show = 0xffffffff, filter = null) { this.root = this.currentNode = root; this.whatToShow = show; this.filter = filter; }
  #test(n) { return !(this.whatToShow >>> (n.nodeType - 1) & 1) ? 3 : this.filter ? (this.filter.acceptNode || this.filter).call(this.filter, n) : 1; }
  nextNode() {
    let n = this.currentNode, r = 1;
    for (;;) {
      while (r !== 2 && n.firstChild) { n = n.firstChild; if ((r = this.#test(n)) === 1) return this.currentNode = n; }
      while (n !== this.root && !n.nextSibling) n = n.parentNode;
      if (n === this.root) return null;
      n = n.nextSibling;
      if ((r = this.#test(n)) === 1) return this.currentNode = n;
    }
  }
  parentNode() { for (let n = this.currentNode; n && n !== this.root;) if ((n = n.parentNode) && this.#test(n) === 1) return this.currentNode = n; return null; }
}
Document.prototype.createTreeWalker = function (r, s, f) { return new TreeWalker(r, s, f); };
Document.prototype.createNodeIterator = function (r, s, f) { const w = new TreeWalker(r, s, f); let first = true; return { nextNode() { if (first) { first = false; if (s === undefined || s >>> (r.nodeType - 1) & 1) return r; } return w.nextNode(); } }; };

// ---- tables and dialogs
const methods = (C, m) => { for (const k of Object.keys(Object.getOwnPropertyDescriptors(m))) Object.defineProperty(window[C].prototype, k, { ...Object.getOwnPropertyDescriptor(m, k), enumerable: false }); };
const at = (l, i, what) => { if (i < 0) i += l.length + (what === 'insert' ? 1 : 0); if (i < 0 || i > l.length || what !== 'insert' && i === l.length) throw new DOMException('The index is out of range.', 'IndexSizeError'); return i; };
const kids = (e, ...t) => [...e.children].filter(c => t.includes(c.localName));
const rowsOf = {
  insertRow(i = -1) { const l = [...this.rows], r = document.createElement('tr'); i = at(l, i, 'insert'); if (l[i]) l[i].before(r); else if (this.localName === 'table') { (l.length ? l.at(-1).parentNode : this.tBodies[0] || this.createTBody()).append(r); } else this.append(r); return r; },
  deleteRow(i) { this.rows[at(this.rows, i)].remove(); },
};
methods('HTMLTableElement', { get rows() { return [...kids(this, 'thead').flatMap(s => kids(s, 'tr')), ...[...this.children].flatMap(c => c.localName === 'tr' ? [c] : c.localName === 'tbody' ? kids(c, 'tr') : []), ...kids(this, 'tfoot').flatMap(s => kids(s, 'tr'))]; },
  get tBodies() { return kids(this, 'tbody'); }, get tHead() { return kids(this, 'thead')[0] || null; }, get tFoot() { return kids(this, 'tfoot')[0] || null; }, get caption() { return kids(this, 'caption')[0] || null; },
  createTBody() { const b = document.createElement('tbody'); this.append(b); return b; }, createTHead() { if (this.tHead) return this.tHead; const h = document.createElement('thead'); this.prepend(h); return h; }, createTFoot() { if (this.tFoot) return this.tFoot; const f = document.createElement('tfoot'); this.append(f); return f; }, ...rowsOf });
methods('HTMLTableSectionElement', { get rows() { return kids(this, 'tr'); }, ...rowsOf });
methods('HTMLTableRowElement', { get cells() { return kids(this, 'td', 'th'); }, get rowIndex() { const t = this.closest('table'); return t ? t.rows.indexOf(this) : -1; }, get sectionRowIndex() { return this.parentNode ? kids(this.parentNode, 'tr').indexOf(this) : -1; },
  insertCell(i = -1) { const c = document.createElement('td'), l = this.cells; this.insertBefore(c, l[at(l, i, 'insert')] || null); return c; }, deleteCell(i) { this.cells[at(this.cells, i)].remove(); } });
methods('HTMLDialogElement', {
  returnValue: '',
  show() { this.open = true; }, showModal() { if (this.open) throw new DOMException('The dialog is already open.', 'InvalidStateError'); N.modal(this, true); this.setAttribute('open', ''); const f = this.querySelector('[autofocus],button,input,select,textarea,a[href]'); if (f) f.focus(); },
  close(v) { if (!this.open) return; N.modal(this, false); this.open = false; if (v !== undefined) Object.defineProperty(this, 'returnValue', { value: String(v), writable: true, configurable: true }); N.post(() => this.dispatchEvent(N.trusted('Event', 'close'))); },
});
methods('HTMLMediaElement', { play() { return Promise.reject(new DOMException('Media playback is not supported.', 'NotSupportedError')); }, pause() {}, load() {}, canPlayType: () => '' });
for (const C of ['HTMLVideoElement', 'HTMLAudioElement']) Object.setPrototypeOf(window[C].prototype, HTMLMediaElement.prototype);
})
