import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { session } from '../lib/session';
import { narrow } from '../lib/viewport';
import { SignIn } from './SignIn';
import { Setup } from './Setup';

let root: HTMLElement;
const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } });

function mount(node: preact.ComponentChild) {
  vi.stubGlobal('fetch', async () => json({}));
  narrow.value = true;
  root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(node, root));
}

afterEach(() => {
  act(() => render(null, root));
  document.body.innerHTML = '';
  session.value = undefined;
  narrow.value = false;
  vi.unstubAllGlobals();
});

describe('Sign in and Setup on a phone', () => {
  it('Sign in shows the logo and says whether the connection is encrypted', () => {
    session.value = { authenticated: false, needsSetup: false, hostName: 'homelab-01' };
    mount(<SignIn />);
    expect(root.querySelector('.auth.mauth .mlogo')).toBeTruthy();
    expect(root.querySelector('.msecure')!.textContent).toBe(`${location.host} · not encrypted (HTTP)`);
  });

  it('Setup shows its step as a header and four segments', () => {
    session.value = { authenticated: false, needsSetup: true, hostName: 'homelab-01' };
    mount(<Setup signedIn={false} />);
    expect(root.querySelector('.msetuphead')!.textContent).toContain('Step 1 of 4');
    const segs = [...root.querySelectorAll('.msegs li')];
    expect(segs).toHaveLength(4);
    expect(segs.map((s) => s.classList.contains('on'))).toEqual([true, false, false, false]);
  });
});
