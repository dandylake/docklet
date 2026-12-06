// What's typed on the Run page. It lives outside the page, so leaving Run and
// coming back finds it as it was; Cancel and Run another clear it.
import { signal } from '@preact/signals';
import type { Mode } from '../../lib/run';
import { getTemplate } from '../../lib/templates';

export interface Draft {
  mode: Mode;
  command: string;
  project: string;
  yaml: string;
  pull: boolean;
  /** The template the Compose file came from; '' for none (Blank). */
  template: string;
  /** Values for the file's fill-ins, by name. */
  values: Record<string, string>;
}

export const blankDraft = (): Draft => ({ mode: 'compose', command: '', project: '', yaml: '', pull: true, template: '', values: {} });

export const draft = signal<Draft>(blankDraft());

export function setDraft(patch: Partial<Draft>) {
  draft.value = { ...draft.value, ...patch };
}

export function clearDraft() {
  draft.value = blankDraft();
}

/**
 * Starts the Compose file from a saved template ("" is Blank). The project name
 * follows the template unless one was typed; non-secret values start at their
 * defaults. Returns an error message, or '' when it worked.
 */
export async function pickTemplate(id: string): Promise<string> {
  const d = draft.peek();
  const typedName = d.project.trim() !== '' && d.project !== d.template;
  if (!id) {
    setDraft({ mode: 'compose', template: '', yaml: '', values: {}, project: typedName ? d.project : '' });
    return '';
  }
  try {
    const t = await getTemplate(id);
    const values: Record<string, string> = {};
    for (const v of t.vars) if (!v.secret && v.hasDefault && v.default) values[v.name] = v.default;
    setDraft({ mode: 'compose', template: t.id, yaml: t.yaml ?? '', values, project: typedName ? draft.peek().project : t.id });
    return '';
  } catch (e) {
    return (e as Error).message;
  }
}
