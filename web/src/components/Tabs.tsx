// Text tabs with a 2px blue underline on the active one. Links, so each tab has a URL.
import type { ComponentChildren } from 'preact';

export function Tabs(props: { label: string; current: string; items: { key: string; label: ComponentChildren; href: string }[] }) {
  return (
    <nav class="tabs" aria-label={props.label}>
      {props.items.map((t) => (
        <a key={t.key} href={t.href} aria-current={t.key === props.current ? 'page' : undefined}>
          {t.label}
        </a>
      ))}
    </nav>
  );
}
