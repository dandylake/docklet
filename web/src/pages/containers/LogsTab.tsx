// Live logs over the logs/{host}/{id} topic: filter, stdout/stderr, tail size,
// timestamps, wrap, follow (scrolling up pauses it; new lines wait until "Jump to
// latest" or scrolling back to the bottom), download.
import { Component } from 'preact';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { hostPath } from '../../lib/api';
import { live, logsTopic } from '../../lib/stream';
import { clock, int, stamp } from '../../lib/format';
import { Segmented } from '../../components/Segmented';
import { MenuButton } from '../../components/Menu';
import { SearchIcon, CloseIcon } from '../../components/icons';
import { JumpToLatest } from '../../components/JumpToLatest';
import { settings } from '../../lib/settings';
import { lineLevel } from '../../lib/loglevel';

export interface Line {
  s: 'out' | 'err' | 'mark';
  t: string;
  x: string;
  /** A marker between runs that's worth noticing: a crash, a restart. */
  warn?: boolean;
}

/** What the logs topic sends with "ended" and "resumed" (internal/live RunInfo). */
export interface RunInfo {
  exitCode: number;
  oomKilled?: boolean;
  restarts: number;
  policy?: string;
  maxRetries?: number;
}

/** "exit 1", or "out of memory" for an OOM kill. */
function exitWords(i: RunInfo) {
  return i.oomKilled ? 'out of memory' : `exit ${i.exitCode}`;
}

/** The marker when the log ends because the container stopped. */
export function stopMark(name: string, i: RunInfo | null | undefined): Pick<Line, 'x' | 'warn'> {
  if (!i) return { x: `${name} stopped` };
  return { x: `${name} stopped · ${exitWords(i)}`, warn: i.exitCode !== 0 || !!i.oomKilled };
}

/**
 * The marker when it runs again. A restart by its restart policy (the count went up)
 * reads "Restarted · exit 1 · try 4 of ∞" and takes the stop marker's place; a start
 * by hand reads "<name> started again".
 */
export function startMark(name: string, ended: RunInfo | null | undefined, i: RunInfo | null | undefined): Pick<Line, 'x' | 'warn'> & { replace: boolean } {
  if (!ended || !i || i.restarts <= ended.restarts) return { x: `${name} started again`, replace: false };
  const of = i.policy === 'on-failure' && i.maxRetries ? String(i.maxRetries) : '∞';
  return { x: `Restarted · ${exitWords(ended)} · try ${i.restarts} of ${of}`, warn: true, replace: true };
}

const BLOCK = 200;
const MAX_LINES = 10000;
const TAILS = [100, 500, 1000, 5000];

/** 2026-12-03 10:01:12.044 in Docklet's time zone and format. */
export function logTime(t: string) {
  if (!t) return '';
  return stamp(t) || t;
}

/** Holds lines in blocks of 200 so a new batch only changes the last block. */
export class LogBuffer {
  blocks: Line[][] = [];
  count = 0;
  push(lines: Line[]) {
    let last = this.blocks[this.blocks.length - 1];
    let i = 0;
    while (i < lines.length) {
      if (!last || last.length >= BLOCK) {
        last = [];
        this.blocks.push(last);
      } else {
        last = last.slice(); // new identity, so its view re-renders
        this.blocks[this.blocks.length - 1] = last;
      }
      const room = BLOCK - last.length;
      last.push(...lines.slice(i, i + room));
      i += room;
    }
    this.count += lines.length;
    while (this.count > MAX_LINES && this.blocks.length > 1) this.count -= this.blocks.shift()!.length;
  }
  clear() {
    this.blocks = [];
    this.count = 0;
  }
  /** The newest line, if any. */
  last(): Line | undefined {
    const b = this.blocks[this.blocks.length - 1];
    return b?.[b.length - 1];
  }
  /** Replaces the newest line (a stop marker becoming a restart marker). */
  replaceLast(l: Line) {
    const i = this.blocks.length - 1;
    if (i < 0 || !this.blocks[i].length) return;
    const b = this.blocks[i].slice();
    b[b.length - 1] = l;
    this.blocks[i] = b;
  }
}

interface BlockProps {
  lines: Line[];
  ts: boolean;
  q: string;
  /** The time alone (14:02:11), as on a phone. */
  short?: boolean;
}
export class Block extends Component<BlockProps> {
  shouldComponentUpdate(n: BlockProps) {
    return n.lines !== this.props.lines || n.ts !== this.props.ts || n.q !== this.props.q || n.short !== this.props.short;
  }
  render({ lines, ts, q, short }: BlockProps) {
    const when = (t: string) => (short ? (t ? clock(t) : '') : logTime(t));
    return (
      <>
        {lines.map((l, i) =>
          l.s === 'mark' ? (
            <div key={i} class={'l mark' + (l.warn ? ' warn' : '')} role="separator" aria-label={l.x}>
              {ts && !short ? <span class="ts">{logTime(l.t)}</span> : null}
              <span class="x">{short ? l.x : `— ${l.x} —`}</span>
            </div>
          ) : (
            <div key={i} class={rowClass(l)}>
              {ts ? <span class="ts">{when(l.t)}</span> : null}
              <span class="x">{q ? highlight(l.x, q) : l.x}</span>
            </div>
          ),
        )}
      </>
    );
  }
}

/** Red for errors and amber for warnings, read from the text; stderr gets a mark of its own. */
export function rowClass(l: Line) {
  const lvl = lineLevel(l.x);
  return 'l' + (lvl ? ' ' + lvl : '') + (l.s === 'err' ? ' se' : '');
}

function highlight(text: string, q: string) {
  const lower = text.toLowerCase();
  const out: (string | preact.VNode)[] = [];
  let i = 0;
  for (;;) {
    const j = lower.indexOf(q, i);
    if (j < 0) break;
    out.push(text.slice(i, j), <mark key={j}>{text.slice(j, j + q.length)}</mark>);
    i = j + q.length;
  }
  out.push(text.slice(i));
  return out;
}

type Stream = 'all' | 'out' | 'err';

export type LogStatus = { k: 'loading' | 'open' | 'gone' | 'error'; msg?: string };

/**
 * A container's live log: the logs/{host}/{id} topic into a LogBuffer, with follow.
 * While paused, new lines wait in a queue until resume. The markers between runs
 * come from the topic's "ended" and "resumed" events.
 */
export function useLogStream(host: string, id: string, name: string, tail: number) {
  const [follow, setFollow] = useState(true);
  const [pending, setPending] = useState(0);
  const [status, setStatus] = useState<LogStatus>({ k: 'loading' });
  const [, setVersion] = useState(0);
  const buf = useRef(new LogBuffer());
  const wait = useRef<Line[]>([]);
  const followRef = useRef(true);
  followRef.current = follow;
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    buf.current.clear();
    wait.current = [];
    setPending(0);
    setStatus({ k: 'loading' });
    setVersion((v) => v + 1);
    let ended: RunInfo | null | undefined;
    const add = (lines: Line[]) => {
      if (followRef.current) {
        buf.current.push(lines);
        setVersion((v) => v + 1);
      } else {
        wait.current.push(...lines);
        if (wait.current.length > MAX_LINES) wait.current.splice(0, wait.current.length - MAX_LINES);
        setPending(wait.current.length);
      }
    };
    /** A restart's marker takes the stop marker's place when nothing came between them. */
    const mark = (m: Pick<Line, 'x' | 'warn'>, replace: boolean) => {
      const line: Line = { s: 'mark', t: new Date().toISOString(), ...m };
      const w = wait.current;
      if (replace && w.length && w[w.length - 1].s === 'mark') w[w.length - 1] = line;
      else if (replace && !w.length && buf.current.last()?.s === 'mark') {
        buf.current.replaceLast(line);
        setVersion((v) => v + 1);
      } else add([line]);
    };
    return live.subscribe(logsTopic(host, id, tail), (m) => {
      switch (m.type) {
        case 'resync': // a new stream sends the tail again
          buf.current.clear();
          wait.current = [];
          setPending(0);
          setStatus({ k: 'loading' });
          setVersion((v) => v + 1);
          break;
        case 'open':
          setStatus({ k: 'open' });
          break;
        case 'lines':
          setStatus((s) => (s.k === 'loading' ? { k: 'open' } : s));
          add(m.data as Line[]);
          break;
        case 'ended':
          ended = m.data as RunInfo | null;
          mark(stopMark(name, ended), false);
          break;
        case 'resumed': {
          const { replace, ...st } = startMark(name, ended, m.data as RunInfo | null);
          mark(st, replace);
          break;
        }
        case 'gone':
          setStatus({ k: 'gone', msg: m.data?.message });
          break;
        case 'error':
          setStatus({ k: 'error', msg: m.data?.message });
          break;
      }
    });
  }, [host, id, tail]);

  // Keep the newest line in view while following.
  useLayoutEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight;
  });

  const resume = () => {
    if (wait.current.length) buf.current.push(wait.current);
    wait.current = [];
    setPending(0);
    setFollow(true);
    setVersion((v) => v + 1);
  };

  const pause = () => {
    followRef.current = false; // before the next batch lands, not at the next render
    setFollow(false);
  };

  const onScroll = () => {
    const el = box.current!;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    if (follow && !atBottom) pause();
    else if (!follow && atBottom && el.scrollTop > 0) resume();
  };
  // Scrolling up pauses at once: on a busy stream the next batch would otherwise
  // pull the view back down before the scroll event arrives.
  const scrolls = () => box.current!.scrollHeight > box.current!.clientHeight;
  const onWheel = (e: WheelEvent) => {
    if (follow && e.deltaY < 0 && scrolls()) pause();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (follow && (e.key === 'ArrowUp' || e.key === 'PageUp' || e.key === 'Home') && scrolls()) pause();
    else if (!follow && e.key === 'End') resume();
  };
  // A finger dragging the log down (scrolling up) pauses at once too.
  const touchY = useRef(0);
  const onTouchStart = (e: TouchEvent) => (touchY.current = e.touches[0]?.clientY ?? 0);
  const onTouchMove = (e: TouchEvent) => {
    if (follow && (e.touches[0]?.clientY ?? 0) > touchY.current + 6 && scrolls()) pause();
  };

  return { buf: buf.current, box, follow, pending, status, pause, resume, handlers: { onScroll, onWheel, onKeyDown, onTouchStart, onTouchMove } };
}

export function LogsTab(props: { host: string; id: string; name: string }) {
  const [tail, setTail] = useState(500);
  const [stream, setStream] = useState<Stream>('all');
  const [text, setText] = useState('');
  const [ts, setTs] = useState(true);
  const [wrap, setWrap] = useState(false);
  const log = useLogStream(props.host, props.id, props.name, tail);
  const { box, follow, pending, status, pause, resume } = log;
  const buf = { current: log.buf };
  const { onScroll, onWheel, onKeyDown } = log.handlers;

  const q = text.trim().toLowerCase();
  const filterKey = stream + '\u0000' + q;
  const cache = useMemo(() => new WeakMap<Line[], Line[]>(), [filterKey]);
  const blocks = buf.current.blocks.map((b) => {
    if (stream === 'all' && !q) return b;
    let f = cache.get(b);
    if (!f) {
      f = b.filter((l) => l.s === 'mark' || ((stream === 'all' || l.s === stream) && (!q || l.x.toLowerCase().includes(q))));
      cache.set(b, f);
    }
    return f;
  });
  const shown = blocks.reduce((n, b) => n + b.length, 0);
  const dl = new URLSearchParams({ download: '1', tail: 'all', timestamps: ts ? '1' : '0', stdout: stream === 'err' ? '0' : '1', stderr: stream === 'out' ? '0' : '1' });

  return (
    <>
      <div class="logbar">
        <label class="filterbox">
          <SearchIcon size={13} />
          <input aria-label="Filter log lines" placeholder="Filter lines" value={text} onInput={(e) => setText((e.target as HTMLInputElement).value)} onKeyDown={(e) => e.key === 'Escape' && setText('')} />
          {text ? (
            <button type="button" aria-label="Clear filter" onClick={() => setText('')}>
              <CloseIcon size={12} />
            </button>
          ) : null}
        </label>
        <Segmented
          small
          label="Stream"
          value={stream}
          onChange={setStream}
          options={[
            { value: 'all', label: 'All' },
            { value: 'out', label: 'stdout' },
            { value: 'err', label: 'stderr' },
          ]}
        />
        <MenuButton
          label={`Show the last ${int(tail)} lines; change`}
          class="chipbtn plain"
          items={TAILS.map((n) => ({ label: `Last ${int(n)} lines`, onSelect: () => setTail(n), disabled: n === tail }))}
        >
          Last {int(tail)} lines
        </MenuButton>
        <button type="button" class="chipbtn" aria-pressed={ts} onClick={() => setTs(!ts)}>
          Timestamps
        </button>
        <button type="button" class="chipbtn" aria-pressed={wrap} onClick={() => setWrap(!wrap)}>
          Wrap
        </button>
        <div style="display: flex; gap: 6px; margin-left: auto">
          <button type="button" class="follow" aria-pressed={follow} onClick={() => (follow ? pause() : resume())} title={follow ? 'Pause following' : 'Follow new lines'}>
            <span class="dot" />
            {follow ? 'Following' : pending ? `Paused · ${int(pending)} new` : 'Paused'}
          </button>
          <a class="btn sm" style="height: 30px" href={hostPath(props.host, `containers/${encodeURIComponent(props.id)}/logs?${dl}`)} download>
            Download
          </a>
        </div>
      </div>
      <div class="scrollwrap">
        <div ref={box} class={'logbox' + (wrap ? ' wrap' : '') + (settings.value.timeFormat === '12h' ? ' h12' : '')} role="log" aria-label="Container logs" aria-live="off" tabIndex={0} onScroll={onScroll} onWheel={onWheel} onKeyDown={onKeyDown}>
          {blocks.map((b, i) => (
            <Block key={i} lines={b} ts={ts} q={q} />
          ))}
          {status.k === 'loading' ? <div class="note">Loading logs…</div> : null}
          {status.k === 'open' && buf.current.count === 0 ? <div class="note">No log lines yet. New lines appear here as {props.name} writes them.</div> : null}
          {status.k === 'open' && buf.current.count > 0 && shown === 0 ? <div class="note">No lines match.</div> : null}
          {status.k === 'gone' ? <div class="note">{status.msg ?? 'The container was removed.'}</div> : null}
          {status.k === 'error' ? (
            <div class="note red" style="font-family: var(--mono)">
              {status.msg}
            </div>
          ) : null}
        </div>
        {follow ? null : (
          <JumpToLatest
            box={box}
            onClick={() => {
              resume();
              box.current?.focus(); // the button goes away; keep the keyboard in the log
            }}
          >
            {pending ? `Jump to latest · ${int(pending)} new` : 'Jump to latest'}
          </JumpToLatest>
        )}
      </div>
    </>
  );
}
