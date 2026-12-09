// Unmounts every Preact tree after each test. A tree left mounted keeps reacting to
// signals and timers, and when that runs after the test file's jsdom has gone it
// throws ("window is not defined"), which vitest counts against the whole run.
// Preact also runs effect cleanups on a timer of its own (35 ms), so each file
// waits a little at the end for those to finish while the page is still there.
import { afterAll, afterEach } from 'vitest';
import { options, render } from 'preact';

type RootHook = (vnode: unknown, parent: Element) => void;
const hooks = options as unknown as { __?: RootHook };
const roots = new Set<Element>();
const prev = hooks.__;
// options.__ is Preact's (mangled) hook for render(vnode, parent).
hooks.__ = (vnode, parent) => {
  roots.add(parent);
  prev?.(vnode, parent);
};

afterEach(() => {
  const list = [...roots];
  roots.clear();
  for (const r of list) {
    try {
      render(null, r);
    } catch {
      // already gone with the page
    }
  }
  roots.clear();
});

afterAll(() => new Promise((r) => setTimeout(r, 150)));
