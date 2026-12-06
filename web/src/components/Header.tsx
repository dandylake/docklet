// The fixed app header: logo, page tabs, search, Run… and Settings.
// Search belongs to a later milestone and shows disabled.
import { path } from '../lib/router';
import { awayHost } from '../lib/hosts';
import { Logo } from './Logo';
import { GearIcon, PlusIcon, SearchIcon } from './icons';

export const LATER = 'Coming in a later milestone';

const tabs: { label: string; href: string; later?: boolean }[] = [
  { label: 'Dashboard', href: '/' },
  { label: 'Containers', href: '/containers' },
  { label: 'Images', href: '/images' },
  { label: 'Volumes', href: '/volumes' },
  { label: 'Networks', href: '/networks' },
  { label: 'Files', href: '/files' },
];

export function Header() {
  const p = path.value;
  const active = (href: string) => p === href || (href !== '/' && p.startsWith(href + '/'));
  return (
    <header class="header">
      <a href="/" class="brand">
        <Logo />
        Docklet
      </a>
      <nav aria-label="Main" class="nav">
        {tabs.map((t) =>
          t.later ? (
            <span key={t.label} class="off" title={LATER} aria-disabled="true">
              {t.label}
            </span>
          ) : (
            <a key={t.label} href={t.href} aria-current={active(t.href) ? 'page' : undefined}>
              {t.label}
            </a>
          ),
        )}
      </nav>
      <label class="search" title={LATER}>
        <SearchIcon />
        <input aria-label="Search everything" placeholder="Search containers, images, volumes, files" disabled />
        <span class="kbd">/</span>
      </label>
      {awayHost.value ? (
        <button type="button" class="btn" disabled title={`${awayHost.value.name} is offline`}>
          <PlusIcon />
          Run…
        </button>
      ) : (
        <a href="/run" class="btn" aria-current={p === '/run' || p.startsWith('/run/') ? 'page' : undefined}>
          <PlusIcon />
          Run…
        </a>
      )}
      <a href="/settings/security" class="btn icon" aria-label="Settings" aria-current={p.startsWith('/settings') ? 'page' : undefined}>
        <GearIcon />
      </a>
    </header>
  );
}
