// One-shot commands in a running container (POST …/exec, NDJSON output).
// Each run shows its prompt, output and exit code; ↑ and ↓ walk the history.
// The output stays at the bottom unless scrolled up; "Jump to latest" goes back.
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { ApiError, hostPath, ndjson, request } from '../../lib/api';
import { JumpToLatest } from '../../components/JumpToLatest';

export interface Run {
  n: number;
  cmd: string;
  user: string;
  dir: string;
  out: string;
  exit?: number;
  error?: string;
  cancelled?: boolean;
  running: boolean;
}

// Kept per container while the tab is open, so switching tabs doesn't lose them.
const sessions = new Map<string, { runs: Run[]; history: string[]; user?: string; dir?: string }>();
let seq = 0;
const MAX_OUT = 512 * 1024;

/**
 * A container's one-shot console: the runs (kept per container while the page is
 * open), the command being typed with its history, the user and folder it runs as,
 * and running or cancelling a command.
 */
export function useConsole(host: string, id: string, running: boolean, defaultUser: string, defaultDir: string) {
  const key = host + '/' + id;
  if (!sessions.has(key)) sessions.set(key, { runs: [], history: [] });
  const sess = sessions.get(key)!;
  const [runs, setRuns] = useState<Run[]>(sess.runs);
  const [cmd, setCmd] = useState('');
  const [user, setUser] = useState(sess.user ?? defaultUser);
  const [dir, setDir] = useState(sess.dir ?? defaultDir);
  const histPos = useRef(-1);
  const abort = useRef<AbortController | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const busy = runs.some((r) => r.running);

  useEffect(() => {
    sess.user = user;
    sess.dir = dir;
  }, [user, dir]);
  useEffect(() => () => abort.current?.abort(), []);

  const update = (n: number, patch: (r: Run) => Partial<Run>) => {
    sess.runs = sess.runs.map((r) => (r.n === n ? { ...r, ...patch(r) } : r));
    setRuns(sess.runs);
  };

  /** Runs the typed command, or text when given (a quick command). */
  const run = async (text?: string) => {
    const c = (text ?? cmd).trim();
    if (!c || busy || !running) return;
    sess.history = [c, ...sess.history.filter((h) => h !== c)].slice(0, 100);
    histPos.current = -1;
    setCmd('');
    const r: Run = { n: ++seq, cmd: c, user, dir, out: '', running: true };
    sess.runs = [...sess.runs, r].slice(-50);
    setRuns(sess.runs);
    const ctl = new AbortController();
    abort.current = ctl;
    try {
      const res = await request('POST', hostPath(host, `containers/${encodeURIComponent(id)}/exec`), { cmd: c, user, dir }, { signal: ctl.signal });
      await ndjson<{ t: string; d?: string; code?: number; message?: string }>(res, (m) => {
        if (m.t === 'out' || m.t === 'err') update(r.n, (x) => ({ out: x.out.length > MAX_OUT ? x.out : x.out + m.d }));
        else if (m.t === 'exit') update(r.n, () => ({ exit: m.code, running: false }));
        else if (m.t === 'error') update(r.n, () => ({ error: m.message, running: false }));
      });
      update(r.n, (x) => (x.running ? { running: false, error: x.error ?? 'The connection closed before the command finished.' } : {}));
    } catch (e) {
      if ((e as Error).name === 'AbortError') update(r.n, () => ({ running: false, cancelled: true }));
      else update(r.n, () => ({ running: false, error: (e as ApiError).message }));
    } finally {
      abort.current = null;
      input.current?.focus();
    }
  };

  const onKey = (e: KeyboardEvent) => {
    const h = sess.history;
    if (e.key === 'Enter') {
      e.preventDefault();
      run();
    } else if (e.key === 'ArrowUp' && h.length) {
      e.preventDefault();
      histPos.current = Math.min(histPos.current + 1, h.length - 1);
      setCmd(h[histPos.current]);
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      histPos.current = Math.max(histPos.current - 1, -1);
      setCmd(histPos.current < 0 ? '' : h[histPos.current]);
    }
  };

  return { runs, cmd, setCmd, user, setUser, dir, setDir, busy, run, cancel: () => abort.current?.abort(), onKey, input };
}

export function ConsoleTab(props: { host: string; id: string; name: string; running: boolean; defaultUser: string; defaultDir: string }) {
  const con = useConsole(props.host, props.id, props.running, props.defaultUser, props.defaultDir);
  const { runs, cmd, setCmd, user, setUser, dir, setDir, busy, input } = con;
  const [editing, setEditing] = useState<'user' | 'dir' | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const [pinned, setPinned] = useState(true);
  const pinnedRef = useRef(true);
  pinnedRef.current = pinned;

  useLayoutEffect(() => {
    if (pinned && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [runs, pinned]);

  const unpin = () => {
    pinnedRef.current = false;
    setPinned(false);
  };
  const scrolls = () => box.current!.scrollHeight > box.current!.clientHeight;
  const onScroll = () => {
    const el = box.current!;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    if (atBottom && !pinnedRef.current) setPinned(true);
    else if (!atBottom && pinnedRef.current) unpin();
  };
  const run = () => {
    setPinned(true); // a new command shows its output
    con.run();
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Enter') setPinned(true);
    con.onKey(e);
  };

  const opt = (which: 'user' | 'dir', value: string, set: (v: string) => void, label: string) =>
    editing === which ? (
      <input
        class="opt"
        aria-label={label}
        value={value}
        autoFocus
        onInput={(e) => set((e.target as HTMLInputElement).value)}
        onBlur={() => {
          if (!value.trim()) set(which === 'user' ? props.defaultUser : props.defaultDir);
          setEditing(null);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === 'Escape') {
            e.preventDefault();
            (e.target as HTMLInputElement).blur();
            input.current?.focus();
          }
        }}
      />
    ) : (
      <button type="button" class="opt" title={`Change ${label.toLowerCase()}`} onClick={() => setEditing(which)}>
        {which === 'user' ? `user: ${value}` : value}
      </button>
    );

  return (
    <div class="console">
      <div class="scrollwrap">
        <div
          ref={box}
          class="runs"
          role="log"
          aria-label="Console output"
          tabIndex={0}
          onScroll={onScroll}
          onWheel={(e) => pinned && e.deltaY < 0 && scrolls() && unpin()}
          onKeyDown={(e) => pinned && (e.key === 'ArrowUp' || e.key === 'PageUp' || e.key === 'Home') && scrolls() && unpin()}
        >
          {!runs.length ? (
            <span class="hint">{props.running ? `Commands run in ${props.name} with sh -c. Output appears here.` : `${props.name} isn't running. Start it to run commands.`}</span>
          ) : null}
          {runs.map((r) => (
            <div class="run" key={r.n}>
              <div class="cmdline">
                <span class="p">
                  {r.user}@{props.name}:{r.dir} $
                </span>
                <span class="c">{r.cmd}</span>
                <span class="e" style={`color: ${r.running ? 'var(--muted)' : r.exit === 0 ? 'var(--green)' : r.cancelled ? 'var(--muted)' : 'var(--red)'}`}>
                  {r.running ? 'running…' : r.cancelled ? 'cancelled' : r.exit !== undefined ? `exit ${r.exit}` : 'failed'}
                </span>
              </div>
              {r.out ? <div class="out">{r.out.replace(/\n$/, '')}</div> : null}
              {r.error ? <div class="msg">{r.error}</div> : null}
            </div>
          ))}
        </div>
        {pinned ? null : (
          <JumpToLatest
            box={box}
            onClick={() => {
              setPinned(true);
              input.current?.focus();
            }}
          />
        )}
      </div>
      <div class="bar">
        {opt('user', user, setUser, 'User')}
        {opt('dir', dir, setDir, 'Folder')}
        <label class="cmd">
          <span>$</span>
          <input
            ref={input}
            aria-label="Command"
            placeholder={props.running ? `Run a command in ${props.name}` : `Start ${props.name} to run commands`}
            value={cmd}
            disabled={!props.running}
            onInput={(e) => setCmd((e.target as HTMLInputElement).value)}
            onKeyDown={onKey}
            spellcheck={false}
            autocapitalize="off"
            autocomplete="off"
          />
        </label>
        {busy ? (
          <button type="button" class="btn" style="padding: 0 14px" onClick={con.cancel}>
            Cancel
          </button>
        ) : (
          <button type="button" class="btn" style="padding: 0 14px" disabled={!props.running || !cmd.trim()} onClick={run}>
            Run
          </button>
        )}
        <span class="note">One-shot commands, 2 minute limit. Use ↑ for history. No interactive programs (vim, top).</span>
      </div>
    </div>
  );
}
