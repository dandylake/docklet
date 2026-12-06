// What's typed on the Run page. It lives outside the page, so leaving Run and
// coming back finds it as it was; Cancel and Run another clear it.
import { signal } from '@preact/signals';
import type { Mode } from '../../lib/run';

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
