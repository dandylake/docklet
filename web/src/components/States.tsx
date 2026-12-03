// Empty, no-match and problem states from the States board.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { BoxIcon, SearchIcon } from './icons';

export function EmptyState(props: { icon?: ComponentChildren; title: string; children?: ComponentChildren; action?: ComponentChildren }) {
  return (
    <div class="empty">
      {props.icon ?? <BoxIcon size={28} style="color: var(--blue)" />}
      <h3>{props.title}</h3>
      {props.children ? <p>{props.children}</p> : null}
      {props.action}
    </div>
  );
}

export function NoMatch(props: { query?: string; children?: ComponentChildren; onClear: () => void }) {
  return (
    <EmptyState icon={<SearchIcon size={28} style="color: var(--muted)" />} title={props.query ? `Nothing matches "${props.query}"` : 'Nothing matches these filters'} action={<button type="button" class="btn" onClick={props.onClear}>Clear filters</button>}>
      {props.children}
    </EmptyState>
  );
}

/** Docker can't be reached on a host: what happened, things to check, and a retry countdown. */
export function DockerUnreachable(props: { host: string; error?: string; onRetry: () => Promise<unknown> | void; every?: number }) {
  const every = props.every ?? 10;
  const [left, setLeft] = useState(every);
  const [busy, setBusy] = useState(false);
  const retry = async () => {
    setBusy(true);
    try {
      await props.onRetry();
    } finally {
      setBusy(false);
      setLeft(every);
    }
  };
  useEffect(() => {
    const t = setInterval(() => {
      setLeft((n) => {
        if (n <= 1) {
          retry();
          return every;
        }
        return n - 1;
      });
    }, 1000);
    return () => clearInterval(t);
  }, []);
  return (
    <div class="problem" role="alert">
      <span class="icon">
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true">
          <path d="M21 8 12 3 3 8v8l9 5 9-5zM4 4l16 16" />
        </svg>
      </span>
      <h2>Can't reach Docker on {props.host}</h2>
      {props.error ? <span class="err">{props.error}</span> : null}
      <div class="checklist">
        <b>Things to check</b>
        <span>
          1. The socket is mounted into Docklet: <span class="mono">-v /var/run/docker.sock:/var/run/docker.sock</span>
        </span>
        <span>
          2. Docker is running on the host: <span class="mono">systemctl status docker</span>
        </span>
        <span>
          3. With rootless Docker, mount <span class="mono">$XDG_RUNTIME_DIR/docker.sock</span> instead.
        </span>
      </div>
      <div style="display: flex; gap: 8px; align-items: center">
        <button type="button" class="btn" onClick={retry} disabled={busy}>
          {busy ? <span class="spinner" aria-hidden="true" /> : null}
          Retry now
        </button>
        <span class="muted" style="font-size: 12px" aria-live="off">
          Retrying automatically in {left} s
        </span>
      </div>
    </div>
  );
}

/** A plain error with a retry, for failures other than Docker being down. */
export function LoadError(props: { title?: string; message: string; onRetry: () => void }) {
  return (
    <div class="empty" role="alert">
      <h3>{props.title ?? "Couldn't load this"}</h3>
      <p class="red" style="font-family: var(--mono)">
        {props.message}
      </p>
      <button type="button" class="btn" onClick={props.onRetry}>
        Try again
      </button>
    </div>
  );
}
