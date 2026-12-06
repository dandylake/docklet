// Save as template (board 04): name the template, and choose which of the values
// Docklet found become fill-ins. A ticked value is asked for on each deploy, with
// its current value as the default; a secret keeps no default at all.
import { useEffect, useState } from 'preact/hooks';
import { type Candidate, createTemplate, detectTemplate, type Template, validFillIn } from '../../lib/templates';
import { Dialog } from '../../components/Dialog';
import { Button } from '../../components/Button';
import { ErrorAlert } from '../../components/form';

interface Choice {
  on: boolean;
  name: string;
  secret: boolean;
}

export function SaveTemplateDialog(p: { yaml: string; name?: string; title?: string; onClose: () => void; onSaved: (t: Template) => void }) {
  const [name, setName] = useState(p.name ?? '');
  const [description, setDescription] = useState('');
  const [cands, setCands] = useState<Candidate[] | undefined>(undefined);
  const [choice, setChoice] = useState<Record<string, Choice>>({});
  const [loadErr, setLoadErr] = useState('');
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    detectTemplate(p.yaml).then(
      (r) => {
        setCands(r.candidates);
        setChoice(Object.fromEntries(r.candidates.map((c) => [c.id, { on: c.on, name: c.name, secret: !!c.secret }])));
      },
      (e: Error) => setLoadErr(e.message),
    );
  }, [p.yaml]);

  const set = (id: string, patch: Partial<Choice>) => setChoice((c) => ({ ...c, [id]: { ...c[id], ...patch } }));
  const chosen = (cands ?? []).filter((c) => choice[c.id]?.on);
  // Each chosen fill-in needs a usable name, and one name holds one value.
  const problem = (() => {
    const seen = new Map<string, string>();
    for (const c of chosen) {
      const ch = choice[c.id];
      if (!validFillIn(ch.name)) return `${ch.name || 'A fill-in'} can't be a fill-in name: use letters, digits and _, not starting with a digit.`;
      const was = seen.get(ch.name);
      if (was !== undefined && was !== c.value) return `${ch.name} is used for two different values. Give each its own name.`;
      seen.set(ch.name, c.value);
    }
    return '';
  })();

  const save = async () => {
    if (!name.trim()) {
      setErr('Give the template a name.');
      return;
    }
    setSaving(true);
    setErr('');
    try {
      const t = await createTemplate({ name: name.trim(), description: description.trim(), yaml: p.yaml, fillIns: chosen.map((c) => ({ id: c.id, name: choice[c.id].name, secret: choice[c.id].secret })) });
      p.onSaved(t);
      p.onClose();
    } catch (e) {
      setErr((e as Error).message);
      setSaving(false);
    }
  };

  return (
    <Dialog
      title={p.title ?? 'Save as template'}
      onClose={p.onClose}
      closeButton
      busy={saving}
      size="lg"
      onSubmit={save}
      footer={
        <>
          <Button variant="cancel" onClick={p.onClose} disabled={saving}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" busy={saving} disabled={!!problem || cands === undefined}>
            Save template
          </Button>
        </>
      }
    >
      <div class="tplsave">
        <label class="runfield">
          <span>Name</span>
          <input class="input mono" aria-label="Template name" value={name} maxLength={80} onInput={(e) => setName((e.target as HTMLInputElement).value)} placeholder="Media stack" />
        </label>
        <label class="runfield">
          <span>Description</span>
          <input class="input mono" aria-label="Description" value={description} maxLength={200} onInput={(e) => setDescription((e.target as HTMLInputElement).value)} placeholder="What it's for" />
        </label>
      </div>
      {cands === undefined && !loadErr ? (
        <p class="pvempty">
          <span class="spinner" aria-hidden="true" /> Looking for values to fill in…
        </p>
      ) : null}
      <ErrorAlert>{loadErr}</ErrorAlert>
      {cands?.length ? (
        <>
          <div class="tplsavehead">
            <b>Turn these values into fill-ins</b>
            <span>Docklet found values that usually change between installs. Ticked ones are asked for each time; the current value becomes the default.</span>
          </div>
          <div class="tplcands" role="table" aria-label="Values found">
            <div class="tplcand head" role="row">
              <span role="columnheader" />
              <span role="columnheader">Value found</span>
              <span role="columnheader">Fill-in name</span>
              <span role="columnheader">Secret</span>
            </div>
            {cands.map((c) => {
              const ch = choice[c.id];
              if (!ch) return null;
              return (
                <div key={c.id} class="tplcand" role="row">
                  <span role="cell">
                    <input type="checkbox" checked={ch.on} aria-label={`Make ${ch.secret ? c.where : c.value} a fill-in`} onChange={(e) => set(c.id, { on: (e.target as HTMLInputElement).checked })} />
                  </span>
                  <span role="cell" class="tplval">
                    <span class="mono" title={ch.secret ? undefined : c.value}>
                      {ch.secret ? '••••••••' : c.value}
                    </span>
                    <span>{c.where}</span>
                  </span>
                  <span role="cell">
                    <input class="input mono" aria-label={`Fill-in name for ${c.where}`} value={ch.name} disabled={!ch.on} spellcheck={false} autocapitalize="off" onInput={(e) => set(c.id, { name: (e.target as HTMLInputElement).value })} />
                  </span>
                  <span role="cell" class="tplsec">
                    <input type="checkbox" checked={ch.secret} disabled={!ch.on} aria-label={`Treat ${ch.name} as secret`} onChange={(e) => set(c.id, { secret: (e.target as HTMLInputElement).checked })} />
                  </span>
                </div>
              );
            })}
          </div>
          <span class="tplnote">Secret values are never saved in the template: their default is left empty and they are asked for (or generated) on each deploy.</span>
        </>
      ) : cands ? (
        <p class="pvempty">No values that usually change were found. You can still add fill-ins later by writing ${'{NAME:-default}'} in the file.</p>
      ) : null}
      <ErrorAlert>{err || problem}</ErrorAlert>
    </Dialog>
  );
}
