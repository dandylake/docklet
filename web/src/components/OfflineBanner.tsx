// The amber banner over a remote host's pages while its agent has no link (States
// board): the last known lists stay, dimmed, and actions are paused until it's back.
import { Button } from './Button';
import { Dialog, openDialog } from './Dialog';
import { awayHost } from '../lib/hosts';
import { ago } from '../lib/format';
import { useTick } from '../lib/hooks';

export function OfflineBanner() {
  useTick(30_000);
  const h = awayHost.value;
  if (!h) return null;
  const seen = h.lastSeen ? `Last seen ${ago(h.lastSeen)}.` : '';
  const word = h.state === 'offline' ? 'offline' : 'reconnecting';
  return (
    <div role="status" class="banner away">
      <span class="dot" />
      <span>
        <b>
          {h.name} is {word}.
        </b> {seen} Showing its last known state; actions are paused.
      </span>
      <button type="button" class="linkbtn" onClick={() => troubleshoot(`${h.name} is ${word}`)}>
        Troubleshoot
      </button>
    </div>
  );
}

/** Opens the Troubleshoot dialog, from the banner or an "offline" notification. */
export function troubleshoot(title: string) {
  openDialog((close) => <Troubleshoot title={title} onClose={close} />);
}

function Troubleshoot(props: { title: string; onClose: () => void }) {
  return (
    <Dialog title={props.title} onClose={props.onClose} size="sm" footer={<Button variant="primary" onClick={props.onClose}>Done</Button>}>
      <ul class="tshoot">
        <li>The agent reconnects on its own, so this usually clears without you.</li>
        <li>
          If it doesn't, check the machine is on, and that <code>docker ps</code> shows <code>docklet-agent</code> running.
        </li>
        <li>
          <code>docker logs docklet-agent</code> says why it can't connect.
        </li>
      </ul>
      <p class="muted" style="margin: 12px 0 0; font-size: 12px">
        Settings › <a href="/settings/hosts" onClick={props.onClose}>Hosts</a> shows when it was last seen.
      </p>
    </Dialog>
  );
}

/**
 * While the current host is away, clicks on a page's buttons are paused: the CSS
 * dims them, and this stops a keyboard press too. `.keep` marks ones that still work.
 */
export function pauseActions(e: MouseEvent) {
  const el = (e.target as Element).closest?.('button.btn, a.btn, button.linkbtn, button.mact, button.mlink');
  if (!el || el.closest('.keep, [role=dialog], .menu')) return;
  e.preventDefault();
  e.stopPropagation();
}
