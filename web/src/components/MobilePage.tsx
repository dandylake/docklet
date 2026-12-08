// A phone page (Mobile boards): a header that sticks to the top while the page
// scrolls, with an optional back link, a large title, a subtitle (the host and the
// page's figures), actions on the right, and slots below for a search box and chips.
// Select mode swaps the title row for the SelectBar header.
import type { ComponentChildren } from 'preact';
import { currentHost, hostLabel, manyHosts } from '../lib/hosts';
import { openDialog } from './Dialog';
import { HostSheet } from './MobileShell';
import { ChevronDown, ChevronLeft, SearchIcon } from './icons';

export interface MobilePageProps {
  title: ComponentChildren;
  /** The section's label when the title isn't plain text. */
  label?: string;
  sub?: ComponentChildren;
  back?: { href: string; label: string };
  actions?: ComponentChildren;
  /** Replaces the title row: select mode's header. */
  head?: ComponentChildren;
  /** Under the title row: search, chips, a path bar. */
  below?: ComponentChildren;
  class?: string;
  children?: ComponentChildren;
}

export function MobilePage(p: MobilePageProps) {
  const label = p.label ?? (typeof p.title === 'string' ? p.title : undefined);
  return (
    <section class={'mscreen' + (p.class ? ' ' + p.class : '')} aria-label={label}>
      <header class="mpage">
        {p.back && !p.head ? (
          <a class="mback" href={p.back.href}>
            <ChevronLeft size={20} />
            {p.back.label}
          </a>
        ) : null}
        {p.head ?? (
          <div class="mprow">
            <span class="mptitle">
              <h1>{p.title}</h1>
              {p.sub != null ? <span class="mpsub">{p.sub}</span> : null}
            </span>
            {p.actions ? <span class="mpacts">{p.actions}</span> : null}
          </div>
        )}
        {p.below}
      </header>
      <div class="mbody">{p.children}</div>
    </section>
  );
}

/**
 * A page subtitle's host: the plain name with one host; with two or more a button
 * that opens the host sheet, as the shell's top bar does. Figures follow after " · ".
 */
export function HostLine(props: { host?: string; children?: ComponentChildren }) {
  const host = props.host ?? currentHost.value;
  const name = hostLabel(host);
  const rest = props.children != null && props.children !== '' ? <> · {props.children}</> : null;
  if (!manyHosts()) {
    return (
      <>
        {name}
        {rest}
      </>
    );
  }
  return (
    <>
      <button type="button" class="mphost" aria-label={`Host: ${name}. Switch host`} onClick={() => openDialog((close) => <HostSheet onClose={close} />)}>
        {name}
        <ChevronDown size={11} />
      </button>
      {rest}
    </>
  );
}

/** The round header button: Select, Done, + and ⋯. */
export function HeadButton(props: { label?: string; onClick: () => void; children: ComponentChildren; icon?: boolean; pressed?: boolean; disabled?: boolean }) {
  return (
    <button
      type="button"
      class={props.icon ? 'mhbtn icon' : 'mhbtn'}
      aria-label={props.label}
      aria-pressed={props.pressed}
      disabled={props.disabled}
      onClick={props.onClick}
    >
      {props.children}
    </button>
  );
}

/** The search box under a page title: 16 px text, so iOS doesn't zoom into it. */
export function MobileSearch(props: { label: string; placeholder: string; value: string; onValue: (v: string) => void; after?: ComponentChildren }) {
  return (
    <div class="msearchrow">
      <label class="msearch">
        <SearchIcon size={16} />
        <input type="search" aria-label={props.label} placeholder={props.placeholder} value={props.value} onInput={(e) => props.onValue(e.currentTarget.value)} />
      </label>
      {props.after}
    </div>
  );
}
