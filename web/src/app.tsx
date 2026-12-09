import { useEffect } from 'preact/hooks';
import { useSignal, useSignalEffect } from '@preact/signals';
import { onUnauthorized } from './lib/api';
import { installRouter, match, navigate, path, query } from './lib/router';
import { loadSession, session } from './lib/session';
import { loadSettings } from './lib/settings';
import { live } from './lib/stream';
import { awayHost, hostFromQuery, loadHosts, watchHosts, withHost } from './lib/hosts';
import { jobViewers, watchJobs } from './lib/jobs';
import { watchNotices } from './lib/notices';
import { Header } from './components/Header';
import { MobileHeader, TabBar, bars } from './components/MobileShell';
import { selectMode } from './components/SelectBar';
import { narrow } from './lib/viewport';
import { ExposureBar } from './components/ExposureBar';
import { OfflineBanner, pauseActions } from './components/OfflineBanner';
import { NotFound } from './pages/NotFound';
import { SignIn } from './pages/SignIn';
import { Dashboard } from './pages/dashboard/Dashboard';
import { Containers } from './pages/containers/Containers';
import { ContainerDetail } from './pages/containers/Detail';
import { Images } from './pages/images/Images';
import { Updates } from './pages/images/Updates';
import { PushGuide } from './pages/settings/PushGuide';
import { Volumes } from './pages/volumes/Volumes';
import { Networks } from './pages/networks/Networks';
import { Files } from './pages/files/Files';
import { Editor } from './pages/editor/Editor';
import { Settings } from './pages/settings/Settings';
import { Setup } from './pages/Setup';
import { DialogHost } from './components/Dialog';
import { Toasts } from './components/Toasts';
import { RunPage } from './pages/run/RunPage';
import { More } from './pages/More';
import { SearchPage } from './pages/search/Search';

// A deploy's notification reopens its output on the Run page.
jobViewers.deploy = (j) => navigate(withHost(`/run?job=${encodeURIComponent(j.id)}`, j.host));

const PUBLIC = ['/setup', '/signin'];

export function App() {
  useEffect(() => {
    installRouter();
    loadSession().catch(() => {
      // Docklet itself is unreachable: retry until it answers.
      const t = setInterval(() => loadSession().then(() => clearInterval(t), () => {}), 3000);
    });
    return onUnauthorized(() => {
      if (session.value?.authenticated) {
        session.value = { authenticated: false, needsSetup: false, hostName: session.value.hostName, displayName: session.value.displayName };
      }
    });
  }, []);

  // The tab reads "<display name> · Docklet".
  useSignalEffect(() => {
    const name = session.value?.displayName || session.value?.hostName;
    document.title = name ? `${name} · Docklet` : 'Docklet';
  });

  // Send people to the right place for their session.
  useSignalEffect(() => {
    const s = session.value;
    const p = path.value;
    if (!s) return;
    if (!s.authenticated) {
      const want = s.needsSetup ? '/setup' : '/signin';
      if (p !== want) {
        const next = !PUBLIC.includes(p) && p !== '/' ? '?next=' + encodeURIComponent(p + window.location.search) : '';
        navigate(want + next, { replace: true });
      }
    } else if (PUBLIC.includes(p) && p !== '/setup') {
      navigate(safeNext(query.value.get('next')), { replace: true });
    }
  });

  const s = session.value;
  if (!s) return null;
  if (!s.authenticated) {
    return s.needsSetup ? <Setup signedIn={false} /> : <SignIn />;
  }
  // Setup's last steps (2FA, recovery codes) run signed in.
  if (path.value === '/setup') return <Setup signedIn />;
  return <SignedIn />;
}

/** Only same-site paths are followed after sign-in. */
export function safeNext(next: string | null) {
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\') || next.startsWith('/api/')) return '/';
  return next;
}

function SignedIn() {
  const ready = useSignal(false);
  useEffect(() => {
    live.start();
    const stopJobs = watchJobs();
    const stopNotices = watchNotices();
    let stopHosts = () => {};
    let cancelled = false;
    Promise.all([loadHosts().catch(() => {}), loadSettings().catch(() => {})])
      .finally(() => {
        if (cancelled) return;
        stopHosts = watchHosts();
        ready.value = true;
      });
    return () => {
      cancelled = true;
      stopJobs();
      stopNotices();
      stopHosts();
      live.stop();
    };
  }, []);

  const phone = narrow.value;
  const show = phone ? bars(path.value, selectMode.value) : null;
  return (
    <div class={phone ? 'shell phone' : 'shell'}>
      {!show ? <Header /> : show.top ? <MobileHeader /> : null}
      <ConnectionBanner />
      <ExposureBar />
      {ready.value ? <OfflineBanner /> : null}
      <main class={awayHost.value ? 'content away' : 'content'} onClickCapture={awayHost.value ? pauseActions : undefined}>
        {ready.value ? <Route /> : null}
      </main>
      {show?.tabs ? <TabBar /> : null}
      <DialogHost />
      <Toasts />
    </div>
  );
}

function Route() {
  const p = path.value;
  // A link's ?host= picks the host before the page reads it.
  hostFromQuery(p, query.value);
  let m: Record<string, string> | null;
  if (p === '/') return <Dashboard />;
  if (match('/containers', p)) return <Containers />;
  if ((m = match('/containers/:id/:tab?', p))) return <ContainerDetail key={m.id} name={m.id} tab={m.tab} />;
  if (match('/images/updates', p)) return <Updates />;
  if (match('/images', p)) return <Images />;
  if (match('/volumes', p)) return <Volumes />;
  if (match('/networks', p)) return <Networks />;
  if (match('/files/edit', p)) return <Editor />;
  if (match('/files', p)) return <Files />;
  if ((m = match('/run/:section?', p))) return <RunPage section={m.section} />;
  if (match('/settings/notifications/push', p)) return <PushGuide />;
  if ((m = match('/settings/:section?', p))) return <Settings section={m.section} />;
  if (match('/more', p)) return <More />;
  if (match('/search', p)) return <SearchPage />;
  return <NotFound />;
}

/** Shown when the live stream to Docklet has been down for a few seconds. */
function ConnectionBanner() {
  const show = useSignal(false);
  useSignalEffect(() => {
    const st = live.status.value;
    if (st === 'open' || st === 'closed' || st === 'connecting') {
      show.value = false;
      return;
    }
    const t = setTimeout(() => (show.value = true), 4000);
    return () => clearTimeout(t);
  });
  if (!show.value) return null;
  return (
    <div role="status" class="banner">
      <span class="dot" />
      <span>
        <b>Lost the connection to Docklet.</b> Reconnecting; live updates are paused until then.
      </span>
    </div>
  );
}
