// The upload panel (board 08): "Uploading 3 files · 61%" with Cancel all, then a row
// per file with its progress, chunk and what it's waiting for. A name that's
// already there waits here with Replace and Skip; a paused one offers Resume.
import { useEffect, useState } from 'preact/hooks';
import { fileSize, plural } from '../../lib/format';
import {
  answer,
  cancel,
  cancelAll,
  chunkInfo,
  clearFinished,
  isActive,
  panelsShown,
  resume,
  totals,
  type Upload,
  uploads,
} from '../../lib/uploads';
import { ChevronDown, ChevronRight, CloseIcon } from '../../components/icons';

const COLOR: Record<Upload['state'], string> = {
  waiting: 'var(--muted)',
  sending: 'var(--blue)',
  asking: 'var(--amber)',
  paused: 'var(--red)',
  failed: 'var(--red)',
  done: 'var(--green)',
  skipped: 'var(--muted)',
  cancelled: 'var(--muted)',
};

function stateLabel(u: Upload) {
  switch (u.state) {
    case 'sending':
      return `${u.file.size ? Math.floor((u.sent / u.file.size) * 100) : 100}%`;
    case 'asking':
      return 'Exists';
    default:
      return u.state[0].toUpperCase() + u.state.slice(1);
  }
}

function detail(u: Upload) {
  const size = fileSize(u.file.size);
  const c = chunkInfo(u);
  switch (u.state) {
    case 'sending':
      return c ? `Chunk ${c.n} of ${c.of} · ${fileSize(u.sent)} of ${size} · resumable` : `${fileSize(u.sent)} of ${size}`;
    case 'waiting':
      return u.overwrite ? `${size} · replaces the one already there` : size;
    case 'asking':
      return `${size} · already in ${u.real.replace(/.*\//, '') || u.real}`;
    case 'paused':
    case 'failed':
      return u.error ?? '';
    case 'done':
      return u.replaced ? `${size} · replaced the one that was there` : size;
    default:
      return size;
  }
}

export function UploadPanel() {
  const list = uploads.value;
  const [small, setSmall] = useState(false);
  useEffect(() => {
    panelsShown.value++;
    return () => void panelsShown.value--;
  }, []);
  if (!list.length) return null;

  const active = list.filter(isActive);
  const t = totals(list);
  const done = list.filter((u) => u.state === 'done').length;
  const skipped = list.filter((u) => u.state === 'skipped').length;
  const failed = list.filter((u) => u.state === 'failed' || u.state === 'cancelled').length;
  const title = active.length
    ? `Uploading ${plural(active.length, 'file')} · ${t.pct}%`
    : [`Uploaded ${plural(done, 'file')}`, skipped ? `${skipped} skipped` : '', failed ? `${failed} not uploaded` : ''].filter(Boolean).join(' · ');

  return (
    <section class="uppanel" aria-label="Uploads">
      <header>
        <button type="button" class="upmin" aria-expanded={!small} aria-label={small ? 'Show uploads' : 'Hide the list'} onClick={() => setSmall(!small)}>
          {small ? <ChevronRight size={12} /> : <ChevronDown size={12} />}
        </button>
        <b role="status">{title}</b>
        {active.length ? (
          <button type="button" class="uplink" onClick={cancelAll}>
            Cancel all
          </button>
        ) : (
          <button type="button" class="upx" aria-label="Close" onClick={clearFinished}>
            <CloseIcon size={14} />
          </button>
        )}
      </header>
      {small ? null : (
        <div class="uplist">
          {list.map((u) => {
            const pct = u.state === 'done' ? 100 : u.file.size ? (u.sent / u.file.size) * 100 : 0;
            return (
              <div class="uprow" key={u.key} title={`into ${u.real}`}>
                <span class="uphead">
                  <span class="upname">{u.name}</span>
                  <span class="upstate" style={`color: ${COLOR[u.state]}`}>
                    {stateLabel(u)}
                  </span>
                  {isActive(u) ? (
                    <button type="button" class="upx" aria-label={'Cancel ' + u.name} onClick={() => cancel(u.key)}>
                      <CloseIcon size={12} />
                    </button>
                  ) : null}
                </span>
                <span class="upbar">
                  <span style={`width: ${pct}%; background: ${COLOR[u.state === 'waiting' ? 'sending' : u.state]}`} />
                </span>
                <span class="updetail">{detail(u)}</span>
                {u.state === 'asking' ? (
                  <span class="upacts">
                    <button type="button" class="btn sm" onClick={() => answer(u.key, false)}>
                      Skip
                    </button>
                    <button type="button" class="btn sm danger-text" onClick={() => answer(u.key, true)}>
                      Replace
                    </button>
                  </span>
                ) : u.state === 'paused' || u.state === 'failed' ? (
                  <span class="upacts">
                    <button type="button" class="btn sm" onClick={() => resume(u.key)}>
                      {u.state === 'paused' ? 'Resume' : 'Try again'}
                    </button>
                  </span>
                ) : null}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
