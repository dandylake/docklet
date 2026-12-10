// Settings · Hosts (board 14): the machines this panel manages, Add host with the
// generated join command, Rename and Revoke….
import { useEffect, useRef, useState } from 'preact/hooks';
import { ApiError, api, del, get, post } from '../../lib/api';
import { type Host, MOUNTS, type MountKey, hostStatus, hosts, isLoopback, joinCommand, loadHosts, nameProblem } from '../../lib/hosts';
import { settings } from '../../lib/settings';
import { live } from '../../lib/stream';
import { ago, bytes, dayMonth, duration } from '../../lib/format';
import { copyText, useTick } from '../../lib/hooks';
import { Button } from '../../components/Button';
import { Checkbox, ErrorAlert, Field, TextInput } from '../../components/form';
import { Dialog, openDialog } from '../../components/Dialog';
import { ConfirmItsYou } from '../../components/ConfirmItsYou';
import { notify } from '../../components/Toasts';
import { Pill, StatusDot } from '../../components/Status';

/** The address agents dial: General's Public URL, else the one this tab uses. */
export function panelAddress() {
  return settings.value.publicUrl || location.origin;
}

export function HostsSettings() {
  const [adding, setAdding] = useState(false);
  useEffect(() => {
    loadHosts().catch(() => {});
  }, []);
  return (
    <>
      <section class="sbox flush" aria-label="Hosts">
        <div class="shead">
          <div>
            <h2>Hosts</h2>
            <span>Machines this panel manages. Remote machines run a small agent that connects out to {panelAddress()}.</span>
          </div>
          <button type="button" class="btn" aria-expanded={adding} onClick={() => setAdding(!adding)}>
            <PlusIcon />
            {adding ? 'Cancel' : 'Add host'}
          </button>
        </div>
        {adding ? <AddHost onClose={() => setAdding(false)} /> : null}
        <HostTable />
      </section>
      <section class="sbox hfacts" aria-label="How agents work">
        <div>
          <span>Agents dial out</span>
          <span>An agent opens one connection to the panel and keeps it alive. No ports open on the agent machine.</span>
        </div>
        <div>
          <span>Tokens are single use</span>
          <span>A join token works once and expires after 30 minutes. The agent then gets its own credential.</span>
        </div>
        <div>
          <span>Revoking is instant</span>
          <span>Revoke disconnects the agent and rejects its credential. Containers on that machine keep running.</span>
        </div>
      </section>
    </>
  );
}

function PlusIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

interface NewJoin {
  id: string;
  token: string;
  expiresAt: string;
  panel: string;
  panelFrom: 'settings' | 'browser';
  image: string;
}

interface JoinState {
  state: 'waiting' | 'joined' | 'gone';
  host?: { id: string; name: string };
}

/** A name for the next host that isn't taken: host-2, host-3… */
function suggestName(taken: string[]) {
  for (let i = taken.length + 1; ; i++) {
    const n = `host-${i}`;
    if (!taken.some((t) => t.toLowerCase() === n)) return n;
  }
}

/**
 * Adding a host: the name, the mounts to offer, and a join token made at once and
 * dropped when this unmounts before the agent connects. The command updates as the
 * name and mounts change; joined turns set when the agent dials in.
 */
export function useAddHost() {
  useTick(1000);
  const taken = (hosts.value ?? []).map((h) => h.name);
  const [name, setName] = useState(() => suggestName(taken));
  const [mounts, setMounts] = useState<Set<MountKey>>(() => new Set(MOUNTS.map((m) => m.key)));
  const [join, setJoin] = useState<NewJoin | null>(null);
  const [joined, setJoined] = useState<{ id: string; name: string } | null>(null);
  const [err, setErr] = useState('');
  const [copied, setCopied] = useState(false);
  const joinRef = useRef<NewJoin | null>(null);
  const joinedRef = useRef(false);

  const start = async () => {
    setErr('');
    try {
      const j = await post<NewJoin>('/api/hosts', { name: nameProblem(name, taken) ? suggestName(taken) : name.trim(), mounts: [...mounts] });
      joinRef.current = j;
      setJoin(j);
    } catch (e) {
      setErr((e as ApiError).message);
    }
  };
  useEffect(() => {
    start();
    // Closing the panel before the agent connects invalidates the token.
    return () => {
      const j = joinRef.current;
      if (j && !joinedRef.current) del(`/api/hosts/joins/${encodeURIComponent(j.id)}`).catch(() => {});
    };
  }, []);

  // Turn the waiting line green when the agent connects.
  useEffect(() => {
    if (!join) return;
    const check = () =>
      get<JoinState>(`/api/hosts/joins/${encodeURIComponent(join.id)}`).then((s) => {
        if (s.state === 'joined' && s.host && !joinedRef.current) {
          joinedRef.current = true;
          setJoined(s.host);
          loadHosts().catch(() => {});
        }
      }, () => {});
    const off = live.subscribe('hosts', check);
    const t = setInterval(check, 5000);
    return () => (off(), clearInterval(t));
  }, [join?.id]);

  // Once it has joined, its name is the new host's: nothing left to check.
  const problem = joined ? null : nameProblem(name, taken);
  const left = join ? new Date(join.expiresAt).getTime() - Date.now() : 0;
  const expired = !!join && left <= 0 && !joined;
  const cmd = join ? joinCommand({ image: join.image, panel: join.panel, name, token: join.token, mounts }) : '';
  const toggle = (k: MountKey, on: boolean) => {
    const next = new Set(mounts);
    if (on) next.add(k);
    else next.delete(k);
    setMounts(next);
  };
  const copy = async () => {
    await copyText(cmd);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  const renew = async () => {
    if (join) del(`/api/hosts/joins/${encodeURIComponent(join.id)}`).catch(() => {});
    setJoin(null);
    await start();
  };
  return { name, setName, mounts, toggle, join, joined, err, copied, copy, renew, problem, left, expired, cmd };
}

function AddHost(props: { onClose: () => void }) {
  const { name, setName, mounts, toggle, join, joined, err, copied, copy, renew, problem, left, expired, cmd } = useAddHost();
  return (
    <div class="addhost" aria-label="Add host">
      <div class="ahrow">
        <Field label="Host name" error={problem && name.trim() ? problem : null} class="ahname">
          {(id, d) => <TextInput id={id} value={name} onValue={setName} invalid={!!problem && !!name.trim()} aria-describedby={d} autoFocus spellcheck={false} disabled={!!joined} />}
        </Field>
        <div class="ahmounts" role="group" aria-label="Give the agent access to">
          <span class="lbl">Give the agent access to</span>
          {MOUNTS.map((m) => (
            <Checkbox key={m.key} small checked={m.key === 'docker.sock' || mounts.has(m.key)} disabled={m.key === 'docker.sock' || !!joined} onChange={(on) => toggle(m.key, on)}>
              <span class="mono">{m.path}</span>
              <span class="muted">{m.why}</span>
            </Checkbox>
          ))}
        </div>
      </div>
      {join && join.panelFrom === 'browser' && isLoopback(join.panel) ? (
        <div class="alert warn" role="note">
          <span>
            Another machine can't reach {new URL(join.panel).host}. Set the address it can use as the Public URL in <a href="/settings/general">General</a>, or open Docklet by its network
            address.
          </span>
        </div>
      ) : null}
      <div class="ahcmd">
        <span class="lbl">
          Run this on the new machine
          <span>{join ? (joined ? 'Token used' : expired ? 'Token expired' : `Single-use token · expires in ${mmss(left)}`) : 'Making a token…'}</span>
        </span>
        <div>
          <pre class={expired ? 'dim' : undefined} aria-label="Join command">
            {cmd || ' '}
          </pre>
          {expired ? (
            <Button onClick={renew}>New token</Button>
          ) : (
            <Button onClick={copy} disabled={!join || !!joined}>
              {copied ? 'Copied' : 'Copy'}
            </Button>
          )}
        </div>
      </div>
      <ErrorAlert>{err}</ErrorAlert>
      {joined ? (
        <div class="ahwait ok" role="status">
          <span class="dot" />
          {joined.name} joined. It's in the list below.
          <button type="button" class="btn row" onClick={props.onClose}>
            Done
          </button>
        </div>
      ) : join && !expired ? (
        <div class="ahwait" role="status">
          <span class="dot" />
          Waiting for {name.trim() || 'the new host'} to connect… It will appear in the list below when it does.
        </div>
      ) : null}
      <span class="snote">The agent controls Docker on that machine, which means root there. So does anyone who can sign in to this panel.</span>
    </div>
  );
}

export function mmss(ms: number) {
  const s = Math.max(0, Math.ceil(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

function HostTable() {
  useTick(30_000);
  const list = hosts.value;
  const [renaming, setRenaming] = useState<string | null>(null);
  if (!list) return null;
  return (
    <div style="overflow-x: auto">
      <table class="stable htable">
        <thead>
          <tr>
            <th>Host</th>
            <th>Status</th>
            <th>Connection</th>
            <th>Docker</th>
            <th>Agent</th>
            <th class="r">Containers</th>
            <th class="r">CPU · Mem</th>
            <th>
              <span class="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((h) => (
            <HostRow key={h.id} h={h} renaming={renaming === h.id} onRename={(on) => setRenaming(on ? h.id : null)} others={list.filter((o) => o.id !== h.id).map((o) => o.name)} />
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Status column: a remote host's link, or the local Docker. */
/** Connection column: "Local", "Connected 6d · 18 ms", "Last seen 3 days ago". */
export function hostConnection(h: Host, now = Date.now()) {
  if (h.local) return 'Local';
  if (h.state === 'online') {
    const parts = [`Connected ${h.connectedAt ? duration(now - new Date(h.connectedAt).getTime()) : ''}`.trim()];
    if (h.latencyMs !== undefined) parts.push(`${Math.max(1, Math.round(h.latencyMs))} ms`);
    return parts.join(' · ');
  }
  return h.lastSeen ? `Last seen ${ago(h.lastSeen, now)}` : 'Not seen yet';
}

function HostRow(props: { h: Host; renaming: boolean; onRename: (on: boolean) => void; others: string[] }) {
  const { h } = props;
  const st = hostStatus(h);
  const away = h.state === 'offline' || h.state === 'reconnecting';
  const kind = h.local ? 'This machine · built-in agent' : `Remote agent${h.joinedAt ? ` · joined ${dayMonth(h.joinedAt)}` : ''}`;
  const figures = !away && h.status.reachable;
  return (
    <tr>
      <td>
        {props.renaming ? (
          <RenameField h={h} others={props.others} onDone={() => props.onRename(false)} />
        ) : (
          <span class="hname">
            <span>{h.name}</span>
            <span>{kind}</span>
          </span>
        )}
      </td>
      <td style="white-space: nowrap">
        <StatusDot tone={st.tone} strong={st.tone !== 'green'}>
          {st.word}
        </StatusDot>
      </td>
      <td>{hostConnection(h)}</td>
      <td class="mono">{h.status.dockerVersion || '—'}</td>
      <td style="white-space: nowrap">
        <span class="mono">{h.status.agentVersion || '—'}</span>
        {h.updateAvailable ? (
          <span style="margin-left: 8px">
            <Pill tone="amber" title="This agent is older than the panel. Update Docklet in Settings › General updates it, or pull the panel's image on that machine and recreate the agent with the same command.">
              Update available
            </Pill>
          </span>
        ) : null}
      </td>
      <td class="r mono">{figures && h.status.containers !== undefined ? h.status.containers : '—'}</td>
      <td class="r mono" style="white-space: nowrap">
        {figures && h.status.memUsed ? `${Math.round(h.status.cpu ?? 0)}% · ${bytes(h.status.memUsed)}` : '—'}
      </td>
      <td class="r" style="white-space: nowrap">
        {props.renaming ? null : (
          <>
            <button type="button" class="btn row" onClick={() => props.onRename(true)}>
              Rename
            </button>
            {h.local ? null : (
              <button type="button" class="btn row danger-text" style="margin-left: 4px" onClick={() => openDialog((close) => <RevokeHost h={h} onClose={close} />)}>
                Revoke…
              </button>
            )}
          </>
        )}
      </td>
    </tr>
  );
}

function RenameField(props: { h: Host; others: string[]; onDone: () => void }) {
  const [name, setName] = useState(props.h.name);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const problem = nameProblem(name, props.others);
  const save = async () => {
    if (problem) return setErr(problem);
    if (name.trim() === props.h.name) return props.onDone();
    setBusy(true);
    try {
      await api('PATCH', `/api/hosts/${encodeURIComponent(props.h.id)}`, { name: name.trim() });
      await loadHosts().catch(() => {});
      props.onDone();
    } catch (e) {
      setErr((e as ApiError).message);
      setBusy(false);
    }
  };
  return (
    <form class="hrename" onSubmit={(e) => (e.preventDefault(), save())} onKeyDown={(e) => e.key === 'Escape' && (e.stopPropagation(), props.onDone())}>
      <TextInput value={name} onValue={(v) => (setName(v), setErr(''))} aria-label={`New name for ${props.h.name}`} invalid={!!err} autoFocus spellcheck={false} />
      <Button type="submit" variant="primary" busy={busy}>
        Save
      </Button>
      <Button variant="cancel" onClick={props.onDone} disabled={busy}>
        Cancel
      </Button>
      {err ? <span class="error">{err}</span> : null}
    </form>
  );
}

/** Revoke host (Dialogs board), then Confirm it's you. */
export function RevokeHost(props: { h: Host; onClose: () => void }) {
  const [confirming, setConfirming] = useState(false);
  const name = props.h.name;
  if (confirming)
    return (
      <ConfirmItsYou
        text={`Revoking ${name} needs your password.`}
        confirmLabel="Revoke"
        danger
        onClose={props.onClose}
        onConfirm={async (password) => {
          await api('DELETE', `/api/hosts/${encodeURIComponent(props.h.id)}`, { password });
          props.onClose();
          notify.ok(`Revoked ${name}`, 'Its agent is disconnected. Containers there keep running.');
          await loadHosts().catch(() => {});
        }}
      />
    );
  return (
    <Dialog
      title={`Revoke ${name}?`}
      label="Revoke host"
      size="sm"
      onClose={props.onClose}
      initialFocus="footer .btn.cancel"
      footer={
        <>
          <Button variant="cancel" onClick={props.onClose}>
            Cancel
          </Button>
          <Button variant="danger" onClick={() => setConfirming(true)}>
            Revoke
          </Button>
        </>
      }
    >
      <p>The agent's credential stops working right away and the host disappears from Docklet.</p>
      <p>Containers on {name} keep running. Remove the docklet-agent container there to clean up, or add the host again later with a new join command.</p>
    </Dialog>
  );
}
