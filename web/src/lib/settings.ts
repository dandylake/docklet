// Settings · General, from /api/settings. Loaded after sign-in; every page reads
// the `settings` signal, which holds the defaults until then.
import { signal } from '@preact/signals';
import { api, get } from './api';

export type TimeFormat = '24h' | '12h';
export type DownloadFormat = 'zip' | 'tar.gz' | 'tar';

export interface Settings {
  displayName: string;
  publicUrl: string;
  /** IANA zone; '' is each browser's own. */
  timeZone: string;
  timeFormat: TimeFormat;
  showHidden: boolean;
  openInEditor: boolean;
  confirmOverwrite: boolean;
  maxEditMB: number;
  downloadFormat: DownloadFormat;
  checkUpdates: boolean;
}

export interface SettingsAnswer {
  settings: Settings;
  /** What an empty display name means: Docker's host name. */
  defaultDisplayName: string;
  /** Fields an environment variable sets, with its name. */
  fixed: Partial<Record<keyof Settings, string>>;
  storage: {
    metricsHours: number;
    events: number;
    activity: { path: string; size: number; cap: number };
  };
}

export const DEFAULTS: Settings = {
  displayName: '',
  publicUrl: '',
  timeZone: '',
  timeFormat: '24h',
  showHidden: false,
  openInEditor: true,
  confirmOverwrite: true,
  maxEditMB: 5,
  downloadFormat: 'zip',
  checkUpdates: true,
};

export const settings = signal<Settings>(DEFAULTS);

export async function loadSettings(): Promise<SettingsAnswer> {
  const a = await get<SettingsAnswer>('/api/settings');
  settings.value = a.settings;
  return a;
}

export async function saveSettings(next: Settings): Promise<SettingsAnswer> {
  const a = await api<SettingsAnswer>('PUT', '/api/settings', next);
  settings.value = a.settings;
  return a;
}

/** The browser's own zone, such as Europe/Warsaw. */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

/** The zone every time is shown in. */
export function zone(): string {
  return settings.value.timeZone || browserZone();
}
