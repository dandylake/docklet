// The Templates tab (board 04): reusable Compose files with values to fill in,
// kept on the panel. Use opens one on the Run tab; Edit opens its compose.yaml in
// the file editor; Import and New template go through Save as template.
import { useEffect, useRef } from 'preact/hooks';
import { editorHref } from '../../lib/files';
import { ago } from '../../lib/format';
import { navigate } from '../../lib/router';
import { deleteTemplate, duplicateTemplate, loadTemplates, type Template, templateFile, templates, templatesDir, templatesErr } from '../../lib/templates';
import { ConfirmDialog, openDialog } from '../../components/Dialog';
import { EmptyState, LoadError } from '../../components/States';
import { type Column, Table } from '../../components/Table';
import { SaveTemplateDialog } from './SaveTemplateDialog';

/** What New template starts from. */
export const BLANK_YAML = 'services:\n  app:\n    image: \n    restart: unless-stopped\n';

const used = (n: number) => (n === 0 ? 'Not used yet' : n === 1 ? 'Used once' : `Used ${n} times`);

/** Where a template's compose.yaml opens in the editor: the panel's own folder. */
export const templateEditHref = (id: string) => editorHref('host:templates', templateFile(id), 'local');

/** Opens Save as template for a Compose file; afterwards the Templates tab shows it. */
export function openSaveTemplate(yaml: string, opts: { name?: string; title?: string; then?: (t: Template) => void } = {}) {
  openDialog((close) => (
    <SaveTemplateDialog
      yaml={yaml}
      name={opts.name}
      title={opts.title}
      onClose={close}
      onSaved={(t) => {
        loadTemplates();
        if (opts.then) opts.then(t);
        else navigate('/run/templates');
      }}
    />
  ));
}

export function Templates() {
  useEffect(() => {
    loadTemplates();
  }, []);
  const list = templates.value;
  const file = useRef<HTMLInputElement>(null);

  const newTemplate = () => openSaveTemplate(BLANK_YAML, { title: 'New template', then: (t) => navigate(templateEditHref(t.id)) });
  // Import reads a Compose file from this computer, then saves it like any other.
  const importFile = async (f: File | undefined) => {
    if (!f) return;
    const text = await f.text();
    const base = f.name.replace(/\.(ya?ml)$/i, '');
    openSaveTemplate(text, { title: 'Import template', name: /^(docker-)?compose$/i.test(base) ? '' : base });
  };
  const remove = (t: Template) =>
    openDialog((close) => (
      <ConfirmDialog
        title={`Delete ${t.name}?`}
        confirmLabel="Delete template"
        danger
        onClose={close}
        onConfirm={async () => {
          await deleteTemplate(t.id);
          await loadTemplates();
        }}
      >
        <p>The template and its fill-ins are deleted. Projects deployed from it keep running and keep their own compose.yaml.</p>
      </ConfirmDialog>
    ));

  const columns: Column<Template>[] = [
    {
      key: 'name',
      header: 'Template',
      cell: (t) => (
        <span class="tplname">
          <span>{t.name}</span>
          {t.description ? <span>{t.description}</span> : null}
        </span>
      ),
    },
    { key: 'services', header: 'Services', class: 'mono', cell: (t) => t.services.join(', ') || '—' },
    {
      key: 'vars',
      header: 'Values to fill in',
      cell: (t) =>
        t.vars.length ? (
          <span class="vchips">
            {t.vars.map((v) => (
              <span key={v.name} class={v.secret ? 'vchip secret' : 'vchip'} title={v.secret ? `${v.label} (secret)` : v.label}>
                {v.name}
              </span>
            ))}
          </span>
        ) : (
          <span class="muted">None</span>
        ),
    },
    { key: 'used', header: 'Used', cell: (t) => used(t.used) },
    { key: 'updated', header: 'Updated', cell: (t) => <span title={t.updated}>{ago(t.updated)}</span> },
    {
      key: 'actions',
      header: 'Actions',
      class: 'r',
      cell: (t) => (
        <>
          <a class="btn row" href={`/run?template=${encodeURIComponent(t.id)}`}>
            Use
          </a>
          <a class="btn row" href={templateEditHref(t.id)}>
            Edit
          </a>
          <button
            type="button"
            class="btn row"
            onClick={async () => {
              await duplicateTemplate(t.id);
              await loadTemplates();
            }}
          >
            Duplicate
          </button>
          <button type="button" class="btn row danger-text" onClick={() => remove(t)}>
            Delete…
          </button>
        </>
      ),
    },
  ];

  return (
    <section class="panel page tplpage" aria-label="Templates">
      <div class="toolbar">
        <div class="title">
          <h2>Templates</h2>
          <span class="sub">Reusable Compose files with fill-in values.{templatesDir.value ? ` Stored in ${templatesDir.value}.` : ''}</span>
        </div>
        <div class="end">
          <input ref={file} type="file" accept=".yaml,.yml,application/yaml,text/yaml" hidden aria-label="Compose file to import" onChange={(e) => importFile((e.target as HTMLInputElement).files?.[0]).finally(() => ((e.target as HTMLInputElement).value = ''))} />
          <button type="button" class="btn" onClick={() => file.current?.click()}>
            Import…
          </button>
          <button type="button" class="btn" onClick={newTemplate}>
            New template
          </button>
        </div>
      </div>
      {templatesErr.value && !list ? (
        <LoadError title="Couldn't load the templates" message={templatesErr.value} onRetry={loadTemplates} />
      ) : list && !list.length ? (
        <EmptyState
          title="No templates yet"
          action={
            <span class="buttons">
              <button type="button" class="btn" onClick={newTemplate}>
                New template
              </button>
              <a class="btn" href="/run">
                Go to Run
              </a>
            </span>
          }
        >
          Save a Compose project you deploy often as a template, and pick which values to fill in each time (ports, folders, passwords). Then choose it on the Run page.
        </EmptyState>
      ) : (
        <>
          <Table label="Templates" columns={columns} rows={list} rowKey={(t) => t.id} minWidth={860} loadingLabel="Loading templates" />
          <p class="tplhint">
            A template is a normal compose.yaml. Values to fill in use Compose's own syntax with a default, for example <span class="mono">{'${MEDIA_DIR:-/srv/media}'}</span>. Deleting a template never touches projects deployed from it.
          </p>
        </>
      )}
    </section>
  );
}
