// Compose templates: reusable Compose files kept on the panel, whose values to
// fill in use Compose's own syntax (${MEDIA_DIR:-/srv/media}). The panel writes
// the values into the file at deploy time; these helpers only read the syntax to
// show the fields and colour the fill-ins.
import { signal } from '@preact/signals';
import { del, get, post } from './api';

/** One fill-in of a saved template. */
export interface TemplateVar {
  name: string;
  label: string;
  secret?: boolean;
  default?: string;
  hasDefault?: boolean;
}

export interface Template {
  id: string;
  name: string;
  description?: string;
  services: string[];
  vars: TemplateVar[];
  used: number;
  created: string;
  updated: string;
  /** Only when one template is fetched. */
  yaml?: string;
}

/** A value Docklet suggests turning into a fill-in. */
export interface Candidate {
  id: string;
  value: string;
  where: string;
  name: string;
  label: string;
  secret?: boolean;
  on: boolean;
}

export const listTemplates = () => get<{ templates: Template[]; dir: string }>('/api/templates');
export const getTemplate = (id: string) => get<Template>(`/api/templates/${encodeURIComponent(id)}`);
export const detectTemplate = (yaml: string) => post<{ candidates: Candidate[]; services: string[] }>('/api/templates/detect', { yaml });
export const createTemplate = (body: { name: string; description: string; yaml: string; fillIns: { id: string; name: string; secret: boolean }[] }) => post<Template>('/api/templates', body);
export const duplicateTemplate = (id: string) => post<Template>(`/api/templates/${encodeURIComponent(id)}/duplicate`);
export const deleteTemplate = (id: string) => del<void>(`/api/templates/${encodeURIComponent(id)}`);

/** The templates as last loaded; undefined until the first load. */
export const templates = signal<Template[] | undefined>(undefined);
export const templatesDir = signal('');
export const templatesErr = signal('');

export async function loadTemplates() {
  try {
    const r = await listTemplates();
    templates.value = r.templates;
    templatesDir.value = r.dir;
    templatesErr.value = '';
  } catch (e) {
    templatesErr.value = (e as Error).message;
  }
}

/** The editor link for a template's compose.yaml (the panel's "templates" folder). */
export const templateFile = (id: string) => `/${id}/compose.yaml`;

/** One ${…} in a line, for colouring. */
const VAR = /\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?])([^}]*))?\}/g;

/**
 * The fill-ins of a Compose file, once each in the order first seen, with their
 * defaults. Mirrors the panel's reading: comments and $$ are skipped.
 */
export function fillIns(yaml: string): TemplateVar[] {
  const seen = new Map<string, TemplateVar>();
  for (const line of yaml.split('\n')) {
    for (const part of varParts(line)) {
      if (!part.v || seen.has(part.v.name)) continue;
      seen.set(part.v.name, part.v);
    }
  }
  return [...seen.values()];
}

/** A line split into text and fill-ins, for colouring; comments are text. */
export function varParts(line: string): { t: string; v?: TemplateVar }[] {
  const out: { t: string; v?: TemplateVar }[] = [];
  const comment = line.search(/(^|\s)#/);
  const code = comment < 0 ? line : line.slice(0, comment);
  let last = 0;
  for (const m of code.matchAll(VAR)) {
    const at = m.index!;
    // $${X} is a literal: count the dollars before it.
    let dollars = 0;
    for (let i = at - 1; i >= 0 && code[i] === '$'; i--) dollars++;
    if (dollars % 2 === 1) continue;
    const def = m[2] === ':-' || m[2] === '-';
    out.push({ t: code.slice(last, at) });
    out.push({ t: m[0], v: { name: m[1], label: labelFor(m[1]), default: def ? m[3] : undefined, hasDefault: def } });
    last = at + m[0].length;
  }
  out.push({ t: line.slice(last) });
  return out.filter((p) => p.t);
}

const KNOWN: Record<string, string> = { TZ: 'Time zone', PUID: 'User ID', PGID: 'Group ID', UMASK: 'File mode mask' };
const ACRONYMS = new Set(['API', 'URL', 'ID', 'DB', 'IP', 'UI', 'SMTP', 'HTTP', 'HTTPS', 'DNS', 'SSL', 'TLS', 'UID', 'GID']);

/** A fill-in's name as words, for one with no label of its own: MEDIA_DIR is "Media dir". */
export function labelFor(name: string) {
  if (KNOWN[name.toUpperCase()]) return KNOWN[name.toUpperCase()];
  const words = name.split('_').filter(Boolean).map((w) => (ACRONYMS.has(w.toUpperCase()) ? w.toUpperCase() : w.toLowerCase()));
  const s = words.join(' ');
  return s ? s[0].toUpperCase() + s.slice(1) : name;
}

/** A fill-in name Compose accepts. */
export const validFillIn = (name: string) => /^[A-Za-z_][A-Za-z0-9_]*$/.test(name);

/** A strong random value made of letters and digits, so it's safe anywhere in YAML. */
export function generateSecret(length = 24) {
  const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
  const max = 256 - (256 % chars.length); // no modulo bias
  let out = '';
  while (out.length < length) {
    for (const b of crypto.getRandomValues(new Uint8Array(length * 2))) {
      if (b < max && out.length < length) out += chars[b % chars.length];
    }
  }
  return out;
}

/**
 * The file with its fill-ins replaced by the values given (else their defaults),
 * for showing what will be deployed. Names in hide show as dots.
 */
export function filled(yaml: string, values: Record<string, string>, hide: Set<string> = new Set()): string {
  return yaml
    .split('\n')
    .map((line) =>
      varParts(line)
        .map((p) => {
          if (!p.v) return p.t;
          const v = values[p.v.name] || p.v.default || '';
          return hide.has(p.v.name) && v ? '••••••••' : v;
        })
        .join(''),
    )
    .join('\n');
}
