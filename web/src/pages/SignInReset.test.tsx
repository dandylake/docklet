import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { session } from '../lib/session';
import { SignIn } from './SignIn';

let posts: { url: string; body: Record<string, unknown> }[];
let root: HTMLElement;
const wait = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } });
function field(label: string) {
  const l = [...root.querySelectorAll('label')].find((x) => x.textContent?.trim() === label)!;
  return document.getElementById(l.getAttribute('for')!) as HTMLInputElement;
}
function type(el: HTMLInputElement, value: string) {
  act(() => {
    el.value = value;
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
}
const submit = () => act(() => void root.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })));

beforeEach(() => {
  posts = [];
  root = document.createElement('div');
  document.body.appendChild(root);
});

afterEach(() => {
  act(() => render(null, root));
  document.body.innerHTML = '';
  session.value = undefined;
  vi.unstubAllGlobals();
});

function serve(setupStatus: string) {
  vi.stubGlobal('fetch', async (u: string, init: RequestInit = {}) => {
    const url = new URL(u, 'http://x').pathname;
    if (init.method === 'POST') {
      const body = JSON.parse(init.body as string);
      posts.push({ url, body });
      if (url === '/api/login') return json({ error: 'The password was reset on the server.', code: 'password_reset' }, 409);
      return json({ status: setupStatus });
    }
    return json({ authenticated: false, needsSetup: false, passwordReset: false, hostName: 'homelab-01' });
  });
}

describe('sign in after docklet reset-password', () => {
  it('asks for the reset code and a new password, then for sign-in when 2FA is on', async () => {
    serve('sign_in');
    session.value = { authenticated: false, needsSetup: false, passwordReset: true, hostName: 'homelab-01' };
    act(() => render(<SignIn />, root));
    expect(root.querySelector('h1')!.textContent).toBe('Choose a new password');
    expect(root.querySelector('.foot')!.textContent).toContain('docker exec docklet docklet reset-password');

    type(field('Reset code'), 'abcd-efgh');
    type(field('New password'), 'a-brand-new-passphrase');
    type(field('Confirm password'), 'a-brand-new-passphrase-typo');
    submit();
    expect(root.textContent).toContain("The passwords don't match.");
    expect(posts).toEqual([]);

    type(field('Confirm password'), 'a-brand-new-passphrase');
    submit();
    await wait();
    await wait();
    expect(posts).toEqual([{ url: '/api/setup', body: { code: 'abcd-efgh', password: 'a-brand-new-passphrase' } }]);
    expect(root.querySelector('h1')!.textContent).toBe('Sign in');
    expect(root.querySelector('.note')!.textContent).toBe('Password set. Sign in with it, then enter your authenticator code.');
    expect(root.querySelector('.foot')!.textContent).toContain('Forgot the password?');
  });

  it('switches to the reset form when sign-in says the password was reset', async () => {
    serve('ok');
    session.value = { authenticated: false, needsSetup: false, hostName: 'homelab-01' };
    act(() => render(<SignIn />, root));
    type(field('Email'), 'admin@example.com');
    type(field('Password'), 'old-password-here');
    submit();
    await wait();
    expect(root.querySelector('h1')!.textContent).toBe('Choose a new password');
  });
});
