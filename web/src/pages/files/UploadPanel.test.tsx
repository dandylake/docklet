import { describe, it, expect, afterEach } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { UploadPanel } from './UploadPanel';
import { type Upload, uploads } from '../../lib/uploads';
import { toastsLift } from '../../components/Toasts';

const one: Upload = {
  key: 1,
  host: 'local',
  t: 'files',
  dir: '/',
  real: '/srv/files',
  name: 'a.txt',
  file: new File(['hello'], 'a.txt'),
  state: 'sending',
  sent: 2,
  chunkSize: 1024,
  overwrite: false,
};

afterEach(() => {
  uploads.value = [];
  document.body.innerHTML = '';
});

describe('UploadPanel', () => {
  it('lifts the notifications above itself while it shows', () => {
    const root = document.createElement('div');
    document.body.appendChild(root);
    act(() => render(<UploadPanel />, root));
    expect(toastsLift.value).toBe(0);

    act(() => void (uploads.value = [one]));
    expect(root.querySelector('.uppanel')).not.toBeNull();
    expect(toastsLift.value).toBeGreaterThan(0);

    act(() => void (uploads.value = []));
    expect(toastsLift.value).toBe(0);

    act(() => void (uploads.value = [one]));
    act(() => render(null, root));
    expect(toastsLift.value).toBe(0);
  });
});
