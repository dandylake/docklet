// The Inspect panel beside a list: name, subtitle, close, fact rows and sections.
import type { ComponentChildren } from 'preact';
import { useEffect } from 'preact/hooks';
import { CloseIcon } from './icons';

export function SidePanel(props: { label: string; name: ComponentChildren; sub?: ComponentChildren; onClose: () => void; children: ComponentChildren }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !document.querySelector('.overlay, .menu')) props.onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [props.onClose]);
  return (
    <aside aria-label={props.label} class="side">
      <div class="head">
        <div>
          <span class="name">{props.name}</span>
          {props.sub ? <span class="sub">{props.sub}</span> : null}
        </div>
        <button type="button" class="x" onClick={props.onClose} aria-label="Close details">
          <CloseIcon />
        </button>
      </div>
      {props.children}
    </aside>
  );
}

export function Facts({ children }: { children: ComponentChildren }) {
  return <div class="facts">{children}</div>;
}

export function Fact(props: { k: ComponentChildren; children: ComponentChildren; plain?: boolean; class?: string }) {
  return (
    <div class="fact">
      <span>{props.k}</span>
      <span class={[props.plain && 'plain', props.class].filter(Boolean).join(' ') || undefined}>{props.children}</span>
    </div>
  );
}

export function Section(props: { title: ComponentChildren; aside?: ComponentChildren; children: ComponentChildren }) {
  return (
    <div class="sect">
      <div class="sect-head">
        <b>{props.title}</b>
        {props.aside != null ? <span>{props.aside}</span> : null}
      </div>
      {props.children}
    </div>
  );
}
