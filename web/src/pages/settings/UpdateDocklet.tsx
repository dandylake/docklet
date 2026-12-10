// Update Docklet (Settings · General · Updates): one button that moves every Docklet
// container to the newest image, the agents on other hosts first, then the panel.
// The run lives on the server (GET/POST /api/updates/docklet), so this page only
// shows it: it polls while the run is under way, rides out the panel's own restart,
// and reloads once the panel answers with a new version, for the new UI.
import { useEffect, useRef, useState } from 'preact/hooks';
import { get, post } from '../../lib/api';
import { Button } from '../../components/Button';
import { ConfirmDialog, openDialog } from '../../components/Dialog';
import { StatusDot, type Tone } from '../../components/Status';
import { dayOrDate } from '../../lib/format';

export interface HostUpdate {
  id: string;
  name: string;
  local?: boolean;
  state: 'waiting' | 'pulling' | 'restarting' | 'done' | 'current' | 'skipped' | 'failed';
  from?: string;
  to?: string;
  version?: string;
  message?: string;
}

export interface DockletRun {
  state: 'running' | 'done' | 'failed';
  target?: string;
  from: string;
  startedAt: string;
  finishedAt?: string;
  hosts: HostUpdate[];
}

interface View {
  version: string;
  run: DockletRun | null;
}

/** How often the page looks while a run is under way. */
export const POLL_MS = 2000;

/** The run, Update Docklet, and whether the panel is away restarting. */
export function useDockletUpdate() {
  const [run, setRun] = useState<DockletRun | null>(null);
  const [away, setAway] = useState(false);
  const loaded = useRef<string | null>(null); // the panel's version when the page loaded

  const wasAway = useRef(false);

  const look = async () => {
    try {
      const v = await get<View>('/api/updates/docklet');
      if (loaded.current === null) loaded.current = v.version;
      else if (v.version !== loaded.current || wasAway.current) {
        // The panel restarted, on a new version or put back on its old one: load
        // its pages again, which shows how the run ended.
        window.location.reload();
        return;
      }
      setAway(false);
      setRun(v.run);
    } catch {
      // The panel is restarting while it updates itself.
      if (run?.state === 'running' || wasAway.current) {
        wasAway.current = true;
        setAway(true);
      }
    }
  };

  useEffect(() => void look(), []);
  const running = run?.state === 'running';
  useEffect(() => {
    if (!running && !away) return;
    const t = setInterval(look, POLL_MS);
    return () => clearInterval(t);
  }, [running, away]);

  const start = async () => {
    const v = await post<View>('/api/updates/docklet');
    setRun(v.run);
  };
  return { run, away, running: running || away, start };
}

/** Asks before Update Docklet starts. */
export function confirmUpdate(latest: string | undefined, start: () => Promise<void>) {
  openDialog((close) => (
    <ConfirmDialog title="Update Docklet?" confirmLabel="Update Docklet" onClose={close} onConfirm={start}>
      <p>
        Docklet pulls its newest image{latest ? ` (${latest})` : ''} on each host and restarts on it, one host at a time: first the agents on your other hosts, then this panel.
      </p>
      <p>
        Each one is checked once it's back; if the new one isn't healthy, Docklet puts the old one back. The panel is unreachable for a minute or so while it restarts, and this page reloads when it's
        back.
      </p>
    </ConfirmDialog>
  ));
}

/** The button, with its confirmation. */
export function UpdateDocklet(props: { primary: boolean; latest?: string; running: boolean; start: () => Promise<void> }) {
  return (
    <Button variant={props.primary ? 'primary' : 'secondary'} onClick={() => confirmUpdate(props.latest, props.start)} busy={props.running} disabled={props.running}>
      {props.running ? 'Updating…' : 'Update Docklet'}
    </Button>
  );
}

const WORDS: Record<HostUpdate['state'], [string, Tone]> = {
  waiting: ['Waiting', 'gray'],
  pulling: ['Pulling the new image', 'blue'],
  restarting: ['Restarting', 'blue'],
  done: ['Updated', 'green'],
  current: ['Already up to date', 'green'],
  skipped: ['Skipped', 'amber'],
  failed: ["Didn't update", 'red'],
};

/** The words for a host's line: "Updated to 0.5.0", "Restarting Docklet". */
export function hostWords(h: HostUpdate): [string, Tone] {
  const [word, tone] = WORDS[h.state] ?? [h.state, 'gray'];
  if (h.state === 'done' && h.version) return [`Updated to ${h.version}`, tone];
  if (h.state === 'restarting') return [h.local ? 'Restarting this panel' : 'Restarting its agent', tone];
  return [word, tone];
}

/** A host's detail: the image it moves to, or why it didn't. */
export function hostDetail(h: HostUpdate) {
  if (h.message) return h.message;
  if (h.to && h.from && h.to !== h.from) return `${h.from} → ${h.to}`;
  return h.to ?? '';
}

/** What a run is doing, or how it ended. */
export function runHead(run: DockletRun, away: boolean) {
  const ended = run.finishedAt ? dayOrDate(run.finishedAt).replace(/^(Today|Yesterday)/, (m) => m.toLowerCase()) : '';
  if (away) return 'Docklet is restarting on its new image…';
  if (run.state === 'done') return `Docklet updated ${ended}`;
  if (run.state === 'failed') return `Docklet's update ended ${ended}, not everywhere`;
  return 'Updating Docklet…';
}

/** The run's lines, one per host, and how it ended. */
export function UpdateProgress(props: { run: DockletRun; away: boolean }) {
  const { run } = props;
  const head = runHead(run, props.away);
  return (
    <div class="supdrun" role="status" aria-live="polite" aria-label="Update Docklet">
      <span>{head}</span>
      <ul>
        {run.hosts.map((h) => {
          const [word, tone] = hostWords(h);
          return (
            <li key={h.id}>
              <span>{h.name}</span>
              <StatusDot tone={tone} strong={tone !== 'gray'}>
                {word}
              </StatusDot>
              <span>{hostDetail(h)}</span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

/** A finished run stays on the page for a day. */
export function showRun(run: DockletRun | null, now = Date.now()) {
  if (!run) return false;
  if (run.state === 'running' || !run.finishedAt) return true;
  return now - new Date(run.finishedAt).getTime() < 24 * 3600_000;
}
