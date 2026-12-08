// Phone-sized windows get the mobile shell: a top bar, a tab bar at the bottom and
// the mobile Home. NARROW is the widest window that counts as one.
import { signal } from '@preact/signals';

export const NARROW = '(max-width: 640px)';

const mq = typeof window !== 'undefined' && typeof window.matchMedia === 'function' ? window.matchMedia(NARROW) : null;

/** True while the window is phone-sized. */
export const narrow = signal(mq?.matches ?? false);
mq?.addEventListener('change', (e) => (narrow.value = e.matches));

/**
 * The visible height while the on-screen keyboard is up (visualViewport.height),
 * so a full-screen page can keep its toolbar and key bar above the keyboard.
 * undefined where the browser has no visualViewport.
 */
export const viewportHeight = signal<number | undefined>(undefined);
/** How far the visible part is scrolled down the page (iOS scrolls it to show the field being typed in). */
export const viewportTop = signal(0);
const vv = typeof window !== 'undefined' ? window.visualViewport : null;
if (vv) {
  const update = () => {
    viewportHeight.value = Math.round(vv.height);
    viewportTop.value = Math.max(0, Math.round(vv.offsetTop));
  };
  update();
  vv.addEventListener('resize', update);
  vv.addEventListener('scroll', update);
}
