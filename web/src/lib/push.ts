// Push in this browser: whether it can, and turning it on and off.
import { post } from './api';

export type PushBlock = 'ios-browser' | 'insecure' | 'unsupported' | 'dev' | 'denied';

const ua = () => navigator.userAgent;
export const isIOS = () => /iPhone|iPad|iPod/.test(ua()) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
export const isAndroid = () => /Android/.test(ua());
/** Opened from the Home Screen (or an installed app) rather than in a browser tab. */
export const standalone = () => window.matchMedia?.('(display-mode: standalone)').matches || (navigator as { standalone?: boolean }).standalone === true;

/** Why push can't be turned on here, or undefined when it can. */
export function pushBlock(): PushBlock | undefined {
  if (isIOS() && !standalone()) return 'ios-browser';
  if (!window.isSecureContext) return 'insecure';
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) return 'unsupported';
  if (import.meta.env.DEV) return 'dev';
  if (Notification.permission === 'denied') return 'denied';
  return undefined;
}

export const BLOCK_TEXT: Record<PushBlock, string> = {
  'ios-browser': 'On an iPhone, only apps on the Home Screen can get push. Add Docklet there first.',
  insecure: 'Browsers only allow push over HTTPS. Reach Docklet through HTTPS to turn it on.',
  unsupported: 'This browser can’t get push.',
  dev: 'Push needs a production build: the development server has no service worker.',
  denied: 'This browser blocked notifications from Docklet. Allow them in its site settings.',
};

/** "Chrome on Windows", for the This browser line. */
export function browserName(): string {
  const u = ua();
  const browser = /Edg\//.test(u) ? 'Edge' : /Firefox\//.test(u) ? 'Firefox' : /Chrome\/|CriOS\//.test(u) ? 'Chrome' : /Safari\//.test(u) ? 'Safari' : 'This browser';
  const os = /iPhone/.test(u) ? 'iPhone' : /iPad/.test(u) ? 'iPad' : /Android/.test(u) ? 'Android' : /Windows/.test(u) ? 'Windows' : /Mac OS X/.test(u) ? 'macOS' : /Linux/.test(u) ? 'Linux' : '';
  return os ? `${browser} on ${os}` : browser;
}

/** This device, as the phone's top card calls it: "this iPhone". */
export function thisDevice(): string {
  return /iPhone/.test(ua()) ? 'this iPhone' : /iPad/.test(ua()) ? 'this iPad' : /Android/.test(ua()) ? 'this phone' : 'this browser';
}

async function registration(): Promise<ServiceWorkerRegistration | undefined> {
  if (!('serviceWorker' in navigator)) return undefined;
  return (await navigator.serviceWorker.getRegistration()) ?? undefined;
}

/** This browser's subscription endpoint, if it has one. */
export async function currentEndpoint(): Promise<string | null> {
  try {
    const reg = await registration();
    const sub = await reg?.pushManager.getSubscription();
    return sub?.endpoint ?? null;
  } catch {
    return null;
  }
}

function keyBytes(b64: string): Uint8Array {
  const s = atob(b64.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((b64.length + 3) % 4));
  return Uint8Array.from(s, (c) => c.charCodeAt(0));
}

/** Asks for permission, subscribes with the panel's key and registers the device. */
export async function turnOnPush(key: string) {
  const block = pushBlock();
  if (block) throw new Error(BLOCK_TEXT[block]);
  if ((await Notification.requestPermission()) !== 'granted') throw new Error('Notifications weren’t allowed.');
  const reg = (await registration()) ?? (await navigator.serviceWorker.register('/sw.js'));
  await navigator.serviceWorker.ready;
  const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(key) as BufferSource });
  const json = sub.toJSON();
  return post('/api/push/devices', { endpoint: json.endpoint, keys: { p256dh: json.keys?.p256dh, auth: json.keys?.auth }, standalone: standalone() });
}

/** Unsubscribes this browser; the caller removes its device from the panel. */
export async function unsubscribe() {
  const reg = await registration();
  const sub = await reg?.pushManager.getSubscription();
  await sub?.unsubscribe();
}
