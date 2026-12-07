import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from 'preact';
import { act } from 'preact/test-utils';
import { signal } from '@preact/signals';
import { useState } from 'preact/hooks';
import { Dialog, ConfirmDialog } from './Dialog';
import { Toasts, toast, toasts, toastsLift, dismiss } from './Toasts';
import { CodeInput } from './form';
import { Table } from './Table';

function mount(node: preact.VNode) {
  const root = document.createElement('div');
  document.body.appendChild(root);
  act(() => render(node, root));
  return root;
}

afterEach(() => {
  document.body.innerHTML = '';
  toasts.value.forEach((t) => dismiss(t.id));
  vi.useRealTimers();
});

describe('Dialog', () => {
  it('closes on Escape, traps Tab and returns focus', () => {
    const opener = document.createElement('button');
    document.body.appendChild(opener);
    opener.focus();
    const onClose = vi.fn();
    const root = mount(
      <Dialog title="Remove nextcloud?" onClose={onClose} footer={<><button>Cancel</button><button>Stop and remove</button></>} />,
    );
    const btns = root.querySelectorAll('footer button');
    expect(document.activeElement).toBe(btns[1]); // last footer button when there's no field
    const dlg = root.querySelector('[role=dialog]')!;
    dlg.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
    // Tab from the last item wraps to the first.
    expect(document.activeElement).toBe(btns[0]);
    dlg.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(onClose).toHaveBeenCalledOnce();
    act(() => render(null, root));
    expect(document.activeElement).toBe(opener);
  });

  it('closes on Escape after its focused control was disabled', () => {
    const onClose = vi.fn();
    const root = mount(<Dialog title="Pull image" onClose={onClose} footer={<button>Pull</button>} />);
    (document.activeElement as HTMLElement).blur(); // what disabling the focused button does
    expect(document.activeElement).toBe(document.body);
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(onClose).toHaveBeenCalledOnce();
    // Escape inside the dialog still closes it once, not twice.
    root.querySelector<HTMLElement>('footer button')!.focus();
    root.querySelector('footer button')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('keeps a confirm dialog open with the error when the action fails', async () => {
    const onClose = vi.fn();
    const root = mount(
      <ConfirmDialog title="Remove?" confirmLabel="Remove" danger onClose={onClose} onConfirm={() => Promise.reject(new Error('conflict: in use'))} />,
    );
    const confirm = [...root.querySelectorAll('footer button')].find((b) => b.textContent === 'Remove') as HTMLButtonElement;
    expect(confirm.className).toContain('danger');
    await act(async () => {
      confirm.click();
    });
    await act(async () => {});
    expect(onClose).not.toHaveBeenCalled();
    expect(root.querySelector('[role=alert]')?.textContent).toContain('conflict: in use');
  });
});

describe('Toasts', () => {
  it('auto-closes success after 5 s, keeps errors, shows at most 4', () => {
    vi.useFakeTimers();
    const root = mount(<Toasts />);
    act(() => {
      toast({ kind: 'err', title: 'Upload failed' });
      toast({ kind: 'ok', title: 'Restarted grafana' });
    });
    expect(root.querySelectorAll('.toast').length).toBe(2);
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect([...root.querySelectorAll('.toast b')].map((b) => b.textContent)).toEqual(['Upload failed']);
    act(() => {
      for (let i = 0; i < 5; i++) toast({ kind: 'warn', title: 'w' + i });
    });
    expect(root.querySelectorAll('.toast').length).toBe(4);
    expect(root.querySelector('.more')?.textContent).toBe('2 more');
    // Newest on top.
    expect(root.querySelector('.toast b')?.textContent).toBe('w4');
  });

  it('keeps a progress toast open until it is done', () => {
    vi.useFakeTimers();
    const root = mount(<Toasts />);
    let t!: ReturnType<typeof toast>;
    act(() => {
      t = toast({ kind: 'info', title: 'Pulling', progress: 0.2 });
    });
    act(() => {
      vi.advanceTimersByTime(10000);
    });
    expect(root.querySelectorAll('.toast').length).toBe(1);
    act(() => t.update({ kind: 'ok', title: 'Pulled', progress: undefined }));
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(root.querySelectorAll('.toast').length).toBe(0);
  });

  it('starts above a panel that holds the corner', () => {
    const root = mount(<Toasts />);
    act(() => {
      toast({ kind: 'ok', title: 'Copied' });
    });
    const stack = root.querySelector<HTMLElement>('.toasts')!;
    expect(stack.style.getPropertyValue('--toasts-bottom')).toBe('');
    act(() => void (toastsLift.value = 300));
    expect(stack.style.getPropertyValue('--toasts-bottom')).toBe('300px');
    act(() => void (toastsLift.value = 0));
    expect(stack.style.getPropertyValue('--toasts-bottom')).toBe('');
  });
});

describe('CodeInput', () => {
  it('fills every box from a paste and reports completion', () => {
    const done = vi.fn();
    function Host() {
      const [v, setV] = useState('');
      return <CodeInput value={v} onValue={setV} onComplete={done} />;
    }
    const root = mount(<Host />);
    const first = root.querySelector('input')!;
    const ev = new Event('paste', { bubbles: true, cancelable: true }) as any;
    ev.clipboardData = { getData: () => ' 482 913 ' };
    act(() => {
      first.dispatchEvent(ev);
    });
    expect([...root.querySelectorAll('input')].map((i) => i.value).join('')).toBe('482913');
    expect(done).toHaveBeenCalledWith('482913');
  });
});

describe('Table', () => {
  it('selects all visible rows and shows the empty state', () => {
    const sel = signal(new Set<string>());
    const rows = [{ n: 'a' }, { n: 'b' }];
    const root = mount(
      <Table label="t" rows={rows} rowKey={(r) => r.n} selection={sel} columns={[{ key: 'n', header: 'Name', cell: (r) => r.n }]} />,
    );
    const all = root.querySelector('th input') as HTMLInputElement;
    act(() => all.click());
    expect([...sel.value]).toEqual(['a', 'b']);
    act(() => all.click());
    expect(sel.value.size).toBe(0);

    const root2 = mount(<Table label="t" rows={[]} rowKey={(r: { n: string }) => r.n} columns={[]} empty={<p>No containers yet</p>} />);
    expect(root2.textContent).toContain('No containers yet');
  });

  it('shows the skeleton only after 300 ms', () => {
    vi.useFakeTimers();
    const root = mount(<Table label="t" rows={undefined} rowKey={(r: { n: string }) => r.n} columns={[]} loadingLabel="Loading containers…" />);
    expect(root.querySelector('.skel')).toBeNull();
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(root.querySelector('.skel')?.textContent).toContain('Loading containers…');
  });
});
