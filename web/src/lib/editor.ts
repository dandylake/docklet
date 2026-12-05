// The editor's side of the /fs API (read with a version tag, save with If-Match),
// and the pure helpers the editor page is built from: which language a file is,
// and which lines changed since the last save (the gutter's green marks).
import { settings } from './settings';
import { api, get } from './api';
import { type Entry, fsPath } from './files';

export interface TextFile {
  text: string;
  /** Sent back with a save, so a file changed meanwhile isn't overwritten. */
  version: string;
  encoding: string; // UTF-8, UTF-8 BOM or Latin-1
  eol: 'LF' | 'CRLF' | '';
  entry: Entry;
  /** Only the last lines were read (files too large to edit). */
  tail?: boolean;
  /** Set for the Compose file of a project in the stacks folder: Save & redeploy. */
  stack?: StackFile;
}

export interface StackFile {
  project: string;
  /** The file Compose reads in the project's folder; redeploy deploys that one. */
  uses: string;
}

export interface Saved {
  version: string;
  entry: Entry;
}

/** The last lines the "Too large" state offers. */
export const TAIL_LINES = 1000;

/** Reads a file for the editor, up to Settings · General's limit. */
export const readText = (host: string, t: string, path: string, opts: { force?: boolean; tail?: number } = {}, signal?: AbortSignal) =>
  get<TextFile>(
    fsPath(host, 'read', { t, path, force: opts.force ? '1' : undefined, tail: opts.tail ? String(opts.tail) : undefined, max: String(settings.value.maxEditMB * 1024 * 1024) }),
    { signal },
  );

export const writeText = (host: string, t: string, path: string, version: string, body: { text: string; encoding: string; eol: string }) =>
  api<Saved>('PUT', fsPath(host, 'write', { t, path }), body, { headers: { 'If-Match': `"${version}"` } });

// ---- languages ----

export interface Lang {
  id: string;
  label: string;
}

/** The picker's languages: Monaco's plain highlighters, plus JSON and Nginx, which Docklet adds. */
export const LANGS: Lang[] = [
  { id: 'plaintext', label: 'Plain text' },
  { id: 'yaml', label: 'YAML' },
  { id: 'json', label: 'JSON' },
  { id: 'shell', label: 'Shell' },
  { id: 'dockerfile', label: 'Dockerfile' },
  { id: 'ini', label: 'INI' },
  { id: 'nginx', label: 'Nginx' },
  { id: 'html', label: 'HTML' },
  { id: 'css', label: 'CSS' },
  { id: 'scss', label: 'SCSS' },
  { id: 'less', label: 'Less' },
  { id: 'javascript', label: 'JavaScript' },
  { id: 'typescript', label: 'TypeScript' },
  { id: 'python', label: 'Python' },
  { id: 'go', label: 'Go' },
  { id: 'markdown', label: 'Markdown' },
  { id: 'xml', label: 'XML' },
  { id: 'sql', label: 'SQL' },
  { id: 'php', label: 'PHP' },
  { id: 'ruby', label: 'Ruby' },
  { id: 'rust', label: 'Rust' },
  { id: 'java', label: 'Java' },
  { id: 'kotlin', label: 'Kotlin' },
  { id: 'cpp', label: 'C / C++' },
  { id: 'csharp', label: 'C#' },
  { id: 'lua', label: 'Lua' },
  { id: 'perl', label: 'Perl' },
  { id: 'powershell', label: 'PowerShell' },
  { id: 'bat', label: 'Batch' },
  { id: 'hcl', label: 'HCL' },
  { id: 'graphql', label: 'GraphQL' },
  { id: 'protobuf', label: 'Protobuf' },
  { id: 'swift', label: 'Swift' },
  { id: 'dart', label: 'Dart' },
  { id: 'elixir', label: 'Elixir' },
  { id: 'r', label: 'R' },
];

export const langLabel = (id: string) => LANGS.find((l) => l.id === id)?.label ?? id;

const BY_EXT: Record<string, string> = {};
for (const [id, exts] of Object.entries({
  yaml: 'yaml yml',
  json: 'json jsonc json5 webmanifest code-workspace',
  shell: 'sh bash zsh ksh ash env',
  ini: 'ini cfg toml properties service timer socket mount target network netdev',
  html: 'html htm xhtml',
  css: 'css',
  scss: 'scss',
  less: 'less',
  javascript: 'js mjs cjs jsx',
  typescript: 'ts mts cts tsx',
  python: 'py pyw',
  go: 'go',
  markdown: 'md markdown',
  xml: 'xml svg xsd xsl plist csproj',
  sql: 'sql',
  php: 'php',
  ruby: 'rb',
  rust: 'rs',
  java: 'java',
  kotlin: 'kt kts',
  cpp: 'c h cpp hpp cc cxx hh',
  csharp: 'cs',
  lua: 'lua',
  perl: 'pl pm',
  powershell: 'ps1 psm1',
  bat: 'bat cmd',
  hcl: 'tf tfvars hcl',
  graphql: 'graphql gql',
  protobuf: 'proto',
  swift: 'swift',
  dart: 'dart',
  elixir: 'ex exs',
  r: 'r',
  dockerfile: 'dockerfile containerfile',
})) {
  for (const e of exts.split(' ')) BY_EXT[e] = id;
}

const BY_NAME: Record<string, string> = {
  dockerfile: 'dockerfile',
  containerfile: 'dockerfile',
  '.env': 'shell',
  '.bashrc': 'shell',
  '.bash_profile': 'shell',
  '.profile': 'shell',
  '.zshrc': 'shell',
  '.gitconfig': 'ini',
  '.editorconfig': 'ini',
  '.npmrc': 'ini',
  '.babelrc': 'json',
  '.eslintrc': 'json',
  '.prettierrc': 'json',
};

const NGINX = /^\s*(server|http|events|location|upstream|stream|map)\b[^;{\n]*\{/m;

/** The language a file is shown in: by name, then a #! line, then (for .conf) a look at the text. */
export function detectLang(name: string, text = ''): string {
  const n = name.toLowerCase();
  if (BY_NAME[n]) return BY_NAME[n];
  if (n.startsWith('dockerfile.') || n.startsWith('containerfile.')) return 'dockerfile';
  if (n.startsWith('.env.')) return 'shell';
  const dot = n.lastIndexOf('.');
  const ext = dot > 0 ? n.slice(dot + 1) : '';
  if (ext === 'conf') return n === 'nginx.conf' || NGINX.test(text.slice(0, 20000)) ? 'nginx' : 'ini';
  if (BY_EXT[ext]) return BY_EXT[ext];
  const bang = /^#!(.*)/.exec(text);
  if (bang) {
    const words = bang[1].trim().split(/\s+/).map((w) => w.replace(/.*\//, ''));
    const prog = (words[0] === 'env' ? words.slice(1).find((w) => !w.startsWith('-')) : words[0]) ?? '';
    if (/^(ba|z|k|da|a)?sh$/.test(prog)) return 'shell';
    if (/^python/.test(prog)) return 'python';
    if (/^(node|deno|bun)$/.test(prog)) return 'javascript';
    if (/^perl/.test(prog)) return 'perl';
    if (/^ruby/.test(prog)) return 'ruby';
  }
  return 'plaintext';
}

/** Compose files can be redeployed from the editor (once stacks exist, in M3). */
export const isComposeFile = (name: string) => /^(docker-)?compose(\.[\w-]+)?\.ya?ml$/i.test(name);

// ---- changed lines ----

export interface LineChange {
  kind: 'added' | 'modified' | 'deleted';
  /** Lines in the current text, from 1. A deletion marks the line after the removed ones (or the last line). */
  start: number;
  end: number;
}

/** Beyond this many differences the middle of a file is marked changed as a whole. */
const MAX_D = 400;

/**
 * Which lines of `now` differ from `saved`, as an editor's gutter shows them:
 * added, modified, or a mark where lines were deleted. A line diff (Myers) on what
 * remains after the common start and end; very different texts get one block.
 */
export function lineChanges(saved: string[], now: string[]): LineChange[] {
  let pre = 0;
  while (pre < saved.length && pre < now.length && saved[pre] === now[pre]) pre++;
  let suf = 0;
  while (suf < saved.length - pre && suf < now.length - pre && saved[saved.length - 1 - suf] === now[now.length - 1 - suf]) suf++;
  const a = saved.slice(pre, saved.length - suf);
  const b = now.slice(pre, now.length - suf);
  if (!a.length && !b.length) return [];

  const ops = myers(a, b);
  const out: LineChange[] = [];
  const total = now.length;
  // Walk the edit script, grouping runs of deletions and insertions between equal lines.
  let i = 0; // in a
  let j = 0; // in b
  let k = 0;
  const flush = (del: number, insFrom: number, ins: number) => {
    if (ins && del) out.push({ kind: 'modified', start: pre + insFrom + 1, end: pre + insFrom + ins });
    else if (ins) out.push({ kind: 'added', start: pre + insFrom + 1, end: pre + insFrom + ins });
    else if (del) {
      const at = Math.min(Math.max(pre + insFrom + 1, 1), Math.max(total, 1));
      out.push({ kind: 'deleted', start: at, end: at });
    }
  };
  if (!ops) {
    flush(a.length, 0, b.length);
    return out;
  }
  while (k < ops.length) {
    if (ops[k] === '=') {
      i++;
      j++;
      k++;
      continue;
    }
    let del = 0;
    let ins = 0;
    const from = j;
    while (k < ops.length && ops[k] !== '=') {
      if (ops[k] === '-') {
        del++;
        i++;
      } else {
        ins++;
        j++;
      }
      k++;
    }
    flush(del, from, ins);
  }
  return out;
}

/** An edit script of '=', '-' (from a) and '+' (from b), or null when it'd take more than MAX_D edits. */
function myers(a: string[], b: string[]): string[] | null {
  const n = a.length;
  const m = b.length;
  const max = Math.min(n + m, MAX_D);
  // trace[d] holds V for k in [-d, d], at index k + d.
  const trace: Int32Array[] = [];
  let v = new Int32Array(1);
  v[0] = 0;
  let found = -1;
  for (let d = 0; d <= max; d++) {
    const next = new Int32Array(2 * d + 1);
    const get = (arr: Int32Array, dd: number, kk: number) => (kk < -dd || kk > dd ? -1 : arr[kk + dd]);
    for (let kk = -d; kk <= d; kk += 2) {
      let x: number;
      if (d === 0) x = 0;
      else if (kk === -d || (kk !== d && get(v, d - 1, kk - 1) < get(v, d - 1, kk + 1))) x = get(v, d - 1, kk + 1);
      else x = get(v, d - 1, kk - 1) + 1;
      let y = x - kk;
      while (x < n && y < m && a[x] === b[y]) {
        x++;
        y++;
      }
      next[kk + d] = x;
      if (x >= n && y >= m) {
        found = d;
        break;
      }
    }
    trace.push(next);
    v = next;
    if (found >= 0) break;
  }
  if (found < 0) return null;

  // Back through the trace to build the script.
  const ops: string[] = [];
  let x = n;
  let y = m;
  for (let d = found; d > 0; d--) {
    const prev = trace[d - 1];
    const kk = x - y;
    const at = (kx: number) => (kx < -(d - 1) || kx > d - 1 ? -1 : prev[kx + d - 1]);
    const down = kk === -d || (kk !== d && at(kk - 1) < at(kk + 1));
    const pk = down ? kk + 1 : kk - 1;
    const px = at(pk);
    const py = px - pk;
    while (x > px && y > py) {
      ops.push('=');
      x--;
      y--;
    }
    ops.push(down ? '+' : '-');
    x = px;
    y = py;
  }
  while (x > 0 && y > 0) {
    ops.push('=');
    x--;
    y--;
  }
  return ops.reverse();
}

/** Splits text into lines the way the editor numbers them. */
export const lines = (text: string) => text.split(/\r\n|\r|\n/);
