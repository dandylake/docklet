// The phone editor's pure parts (board Mobile · Editor): colouring a line, finding
// and replacing, and reading a file's indentation. The textarea sits over the
// coloured copy, so every piece here keeps each character where it was.
import { yamlParts } from '../../lib/run';

export interface Token {
  text: string;
  /** k key, s quoted string, n number or keyword, c comment, p punctuation ("- "). */
  cls?: 'k' | 's' | 'n' | 'c' | 'p';
}

const SCALAR = /^(true|false|yes|no|on|off|null|~|-?\d+(\.\d+)?([eE][-+]?\d+)?[a-zA-Z]{0,2})$/;

/** A value after "key:" or "- ": quoted strings amber, numbers and keywords purple, a trailing comment grey. */
function valueTokens(rest: string): Token[] {
  const out: Token[] = [];
  let body = rest;
  let comment = '';
  // " # …" outside quotes starts a comment.
  let q: string | null = null;
  for (let i = 0; i < rest.length; i++) {
    const ch = rest[i];
    if (q) {
      if (ch === q) q = null;
    } else if (ch === '"' || ch === "'") {
      q = ch;
    } else if (ch === '#' && (i === 0 || /\s/.test(rest[i - 1]))) {
      body = rest.slice(0, i);
      comment = rest.slice(i);
      break;
    }
  }
  const lead = body.match(/^\s*/)![0];
  const trail = body.slice(lead.length).match(/\s*$/)![0];
  const v = body.slice(lead.length, body.length - trail.length);
  if (lead) out.push({ text: lead });
  if (v) out.push({ text: v, cls: /^["']/.test(v) ? 's' : SCALAR.test(v) ? 'n' : undefined });
  if (trail) out.push({ text: trail });
  if (comment) out.push({ text: comment, cls: 'c' });
  return out;
}

/** One line's colours. YAML gets keys, values and comments; other languages their comments. */
export function lineTokens(line: string, lang: string): Token[] {
  if (!line) return [];
  if (lang === 'yaml') {
    if (/^\s*#/.test(line)) return [{ text: line, cls: 'c' }];
    const y = yamlParts(line);
    const out: Token[] = [];
    const dash = y.indent.match(/^(\s*)(- )?(.*)$/)!;
    if (dash[1]) out.push({ text: dash[1] });
    if (dash[2]) out.push({ text: dash[2], cls: 'p' });
    if (dash[3]) out.push({ text: dash[3] });
    if (y.key) out.push({ text: y.key, cls: 'k' });
    return [...out, ...valueTokens(y.rest)];
  }
  const hash = ['shell', 'dockerfile', 'python', 'ruby', 'perl', 'r', 'powershell', 'nginx', 'ini', 'hcl', 'elixir', 'plaintext'].includes(lang);
  const trimmed = line.trimStart();
  if ((hash && trimmed.startsWith('#')) || (!hash && trimmed.startsWith('//')) || (lang === 'ini' && trimmed.startsWith(';'))) return [{ text: line, cls: 'c' }];
  return [{ text: line }];
}

/** The comment the "//" key adds for a language. */
export function commentPrefix(lang: string) {
  if (['javascript', 'typescript', 'go', 'java', 'kotlin', 'cpp', 'csharp', 'rust', 'swift', 'dart', 'php', 'scss', 'less', 'protobuf', 'graphql'].includes(lang)) return '// ';
  if (lang === 'sql' || lang === 'lua') return '-- ';
  if (lang === 'ini') return '; ';
  return '# ';
}

// ---- find and replace ----

export interface FindOptions {
  query: string;
  matchCase: boolean;
  word: boolean;
  regex: boolean;
}

/** The search as a global RegExp, or an error message for a pattern that doesn't compile. */
export function findRegExp(o: FindOptions): RegExp | string | null {
  if (!o.query) return null;
  let src = o.regex ? o.query : o.query.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  if (o.word) src = `\\b(?:${src})\\b`;
  try {
    return new RegExp(src, 'g' + (o.matchCase ? '' : 'i') + 'm');
  } catch (e) {
    return (e as Error).message.replace(/^Invalid regular expression: /, '');
  }
}

/** Where the search matches, as [start, end) offsets. Empty matches are skipped. */
export function findAll(text: string, re: RegExp, max = 5000): [number, number][] {
  const out: [number, number][] = [];
  re.lastIndex = 0;
  for (let m = re.exec(text); m && out.length < max; m = re.exec(text)) {
    if (m[0] === '') {
      re.lastIndex++;
      continue;
    }
    out.push([m.index, m.index + m[0].length]);
  }
  return out;
}

/** What one match becomes: $1 and the like work in a regular expression. */
export function replacement(text: string, at: [number, number], re: RegExp, by: string, regex: boolean) {
  if (!regex) return by;
  const one = new RegExp(re.source, re.flags.replace('g', ''));
  return text.slice(at[0], at[1]).replace(one, by);
}

/** Every match replaced; the text and how many were. */
export function replaceAll(text: string, re: RegExp, by: string, regex: boolean): { text: string; count: number } {
  let count = 0;
  re.lastIndex = 0;
  const out = text.replace(re, (...args) => {
    const m = args[0] as string;
    if (m === '') return m;
    count++;
    if (!regex) return by;
    return m.replace(new RegExp(re.source, re.flags.replace('g', '')), by);
  });
  return { text: out, count };
}

// ---- lines and indentation ----

/** The offset each line starts at. */
export function lineStarts(text: string): number[] {
  const out = [0];
  for (let i = text.indexOf('\n'); i >= 0; i = text.indexOf('\n', i + 1)) out.push(i + 1);
  return out;
}

/** The line (from 0) an offset is on. */
export function lineAt(starts: number[], offset: number) {
  let lo = 0;
  let hi = starts.length - 1;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (starts[mid] <= offset) lo = mid;
    else hi = mid - 1;
  }
  return lo;
}

/** "Spaces: 2", "Tabs": how the file indents, from its first indented lines ("" when nothing is). */
export function detectIndent(text: string): { label: string; unit: string } {
  let tabs = 0;
  let least = 0;
  let seen = 0;
  for (const line of text.split('\n')) {
    if (seen >= 200) break;
    const m = line.match(/^[ \t]+(?=\S)/);
    if (!m) continue;
    seen++;
    if (m[0].startsWith('\t')) tabs++;
    else if (!least || m[0].length < least) least = m[0].length;
  }
  if (!seen) return { label: '', unit: '  ' };
  if (tabs > seen / 2) return { label: 'Tabs', unit: '\t' };
  const n = least >= 2 && least <= 8 ? least : 2;
  return { label: `Spaces: ${n}`, unit: ' '.repeat(n) };
}
