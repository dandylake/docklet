// Turn on push (m45), /settings/notifications/push: why an iPhone needs Docklet on
// its Home Screen for push, and the four steps. Other browsers can turn push on in
// place, so this page says so and offers it.
import { useState } from 'preact/hooks';
import type { ApiError } from '../../lib/api';
import { isIOS, pushBlock, standalone, thisDevice, turnOnPush } from '../../lib/push';
import { get } from '../../lib/api';
import { navigate } from '../../lib/router';
import { MobilePage } from '../../components/MobilePage';
import { notify } from '../../components/Toasts';
import { AlertIcon, BellIcon, PhoneIcon } from '../../components/icons';

const ShareIcon = () => (
  <svg width={18} height={18} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width={1.8} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M12 15V3M8 7l4-4 4 4M5 11v9h14v-9" />
  </svg>
);
const AddIcon = () => (
  <svg width={18} height={18} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width={1.8} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M4 4h16v16H4zM12 8v8M8 12h8" />
  </svg>
);

const STEPS = [
  { title: 'Tap Share', sub: 'The square with an arrow, in Safari’s toolbar', Icon: ShareIcon },
  { title: 'Add to Home Screen', sub: 'Scroll the share sheet to find it', Icon: AddIcon },
  { title: 'Open Docklet from the Home Screen', sub: 'It opens full screen, signed in', Icon: () => <PhoneIcon size={18} /> },
  { title: 'Turn on Push on this iPhone', sub: 'In Settings › Notifications, then tap Allow', Icon: () => <BellIcon size={18} /> },
];

export function PushGuide() {
  const ios = isIOS() && !standalone();
  const block = pushBlock();
  const [busy, setBusy] = useState(false);
  const turnOn = async () => {
    setBusy(true);
    try {
      const { key } = await get<{ key: string }>('/api/push/key');
      await turnOnPush(key);
      notify.ok('Push is on', `Alerts come to ${thisDevice()} now.`);
      navigate('/settings/notifications');
    } catch (e) {
      notify.err("Couldn't turn push on", (e as ApiError).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <MobilePage title={ios ? 'Get alerts on this iPhone' : 'Get alerts here'} back={{ href: '/settings/notifications', label: 'Notifications' }} class="mpushguide">
      <p class="mpgintro">Docklet sends a notification when a container crash-loops, runs out of memory, or a host goes offline, even with the app closed.</p>
      {ios ? (
        <>
          <div class="mpgwarn">
            <AlertIcon size={16} />
            <span>You’re in Safari. iPhone only lets apps on the Home Screen send notifications, so add Docklet there first.</span>
          </div>
          <div class="mgcard mpgsteps">
            {STEPS.map((s, i) => (
              <div key={s.title} class="mpgstep">
                <span class="n">{i + 1}</span>
                <span class="t">
                  <b>{s.title}</b>
                  <span>{s.sub}</span>
                </span>
                <span class="i">
                  <s.Icon />
                </span>
              </div>
            ))}
          </div>
          <p class="mpgnote">Step 4 asks whether Docklet may send notifications. Tap Allow.</p>
        </>
      ) : (
        <button type="button" class="mupdbtn blue" disabled={busy || !!block} onClick={turnOn}>
          Turn on push here
        </button>
      )}
      <p class="mpgnote left">On Android, Chrome can turn them on right here. On a computer, use Settings › Notifications › Turn on push here.</p>
    </MobilePage>
  );
}
