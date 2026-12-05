// Settings · About (board 16): version and update status, System with Copy system
// info and Download diagnostics, Help links, and Licenses.
import { useEffect, useState } from 'preact/hooks';
import { get } from '../../lib/api';
import { date } from '../../lib/format';
import { copyText } from '../../lib/hooks';
import { COMPONENTS, DOCKLET_LICENSE } from '../../lib/licenses';
import { Logo } from '../../components/Logo';
import { LoadError } from '../../components/States';
import { ExternalIcon } from '../../components/icons';
import { notify } from '../../components/Toasts';
import { type UpdateStatus, UpdatePill } from './General';

export const REPO = 'https://github.com/dandylake/docklet';

export interface AboutInfo {
  version: string;
  commit?: string;
  date?: string;
  update: UpdateStatus;
  system: { label: string; value: string }[];
}

/** A release's notes, or the releases page for a development build. */
export function releaseNotes(a: Pick<AboutInfo, 'version' | 'update'>) {
  return a.update.dev ? `${REPO}/releases` : `${REPO}/releases/tag/v${a.version.replace(/^v/, '')}`;
}

export const HELP = [
  { t: 'Exposure guide', d: 'LAN, VPN, reverse proxy or tunnel: how to reach Docklet safely', href: `${REPO}#https` },
  { t: 'Upgrading Docklet', d: 'Pull the new image and recreate the container', href: `${REPO}#upgrade` },
  { t: 'Report a problem', d: 'Attach the diagnostics file from this page', href: `${REPO}/issues/new` },
  { t: 'Source code', d: 'Read, build or contribute', href: REPO },
];

/** System info as plain text, for Copy system info. */
export function systemText(a: AboutInfo) {
  const build = a.commit ? `build ${a.commit}${a.date ? ', released ' + a.date : ''}` : 'development build';
  return [`Docklet ${a.version} (${build})`, ...a.system.map((r) => `${r.label}: ${r.value}`)].join('\n');
}

export function About() {
  const [a, setA] = useState<AboutInfo | null>(null);
  const [err, setErr] = useState('');
  const [copied, setCopied] = useState(false);
  const load = () => {
    setErr('');
    get<AboutInfo>('/api/about').then(setA, (e) => setErr((e as Error).message));
  };
  useEffect(load, []);
  if (err) return <LoadError title="Couldn't load About" message={err} onRetry={load} />;
  if (!a) return null;

  const copy = async () => {
    if (await copyText(systemText(a))) {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } else notify.err("Couldn't copy", 'Your browser blocked the clipboard.');
  };
  const build = a.commit ? `build ${a.commit}${a.date ? ' · released ' + date(a.date + 'T12:00:00Z') : ''}` : 'development build';
  return (
    <>
      <section class="sbox aboutver" aria-label="Version">
        <span class="alogo">
          <Logo size={56} />
        </span>
        <div>
          <span>
            <span class="aname">Docklet</span>
            <span class="aver">{a.version}</span>
            <UpdatePill st={a.update} />
          </span>
          <span>Lightweight Docker manager with a file explorer · {build}</span>
        </div>
        <div class="aacts">
          <a class="btn" href={a.update.state === 'available' && a.update.notesUrl ? a.update.notesUrl : releaseNotes(a)} target="_blank" rel="noopener noreferrer">
            {a.update.state === 'available' ? `${a.update.latest} release notes` : 'Release notes'}
          </a>
          <a class="btn" href={`${REPO}#readme`} target="_blank" rel="noopener noreferrer">
            Documentation
          </a>
        </div>
      </section>

      <div class="arow">
        <section class="sbox asys" aria-label="System">
          <h2>System</h2>
          <dl>
            {a.system.map((r) => (
              <div key={r.label}>
                <dt>{r.label}</dt>
                <dd>{r.value}</dd>
              </div>
            ))}
          </dl>
          <div class="aacts">
            <button type="button" class="btn" onClick={copy}>
              {copied ? 'Copied' : 'Copy system info'}
            </button>
            <a class="btn" href="/api/about/diagnostics" download>
              Download diagnostics
            </a>
          </div>
          <span class="snote">Diagnostics include versions, settings and recent Docklet logs. Passwords, 2FA secrets, tokens and environment values are removed.</span>
        </section>

        <section class="sbox ahelp" aria-label="Help">
          <h2>Help</h2>
          {HELP.map((l) => (
            <a key={l.t} href={l.href} target="_blank" rel="noopener noreferrer">
              <span>
                <span>{l.t}</span>
                <span>{l.d}</span>
              </span>
              <ExternalIcon size={14} />
            </a>
          ))}
        </section>
      </div>

      <section class="sbox alic" aria-label="Licenses">
        <div class="shead">
          <div>
            <h2>Licenses</h2>
            <span>Docklet is released under {DOCKLET_LICENSE}. It includes these open source components.</span>
          </div>
        </div>
        {COMPONENTS.map((c) => (
          <div key={c.name}>
            <span>{c.name}</span>
            <span>{c.use}</span>
            <span>{c.license}</span>
          </div>
        ))}
      </section>
    </>
  );
}
