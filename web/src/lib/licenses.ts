// What Docklet ships, for Settings · About's Licenses. licenses.test.ts fails when
// package.json or go.mod gains a dependency this list doesn't name.

export interface Component {
  name: string;
  use: string;
  license: string;
  /** npm packages and Go modules it covers. */
  npm?: string[];
  go?: string[];
}

export const DOCKLET_LICENSE = 'Apache-2.0';

export const COMPONENTS: Component[] = [
  { name: 'Monaco Editor', use: 'Code editor in the file explorer', license: 'MIT', npm: ['monaco-editor', '@vscode/diff'] },
  { name: 'Marked', use: 'Markdown in the editor (part of Monaco)', license: 'MIT', npm: ['marked'] },
  { name: 'DOMPurify', use: 'Cleans HTML in the editor (part of Monaco)', license: 'MPL-2.0 or Apache-2.0', npm: ['dompurify'] },
  { name: 'Docker CLI', use: 'Runs pasted docker run commands', license: 'Apache-2.0' },
  { name: 'Docker Compose', use: 'Deploys Compose projects', license: 'Apache-2.0' },
  { name: 'Preact', use: 'Interface', license: 'MIT', npm: ['preact'] },
  { name: 'Preact Signals', use: 'Interface state', license: 'MIT', npm: ['@preact/signals', '@preact/signals-core'] },
  { name: 'Inter', use: 'Interface typeface', license: 'OFL-1.1', npm: ['@fontsource/inter'] },
  { name: 'JetBrains Mono', use: 'Monospace typeface', license: 'OFL-1.1', npm: ['@fontsource/jetbrains-mono'] },
  { name: 'Go', use: 'Server runtime and standard library, with time zone data', license: 'BSD-3-Clause' },
  { name: 'golang.org/x/crypto', use: 'Password hashing (Argon2id)', license: 'BSD-3-Clause', go: ['golang.org/x/crypto'] },
  { name: 'golang.org/x/sys', use: 'System calls', license: 'BSD-3-Clause', go: ['golang.org/x/sys'] },
  { name: 'rsc.io/qr', use: 'QR code for two-factor setup', license: 'BSD-3-Clause', go: ['rsc.io/qr'] },
  { name: 'Alpine Linux', use: 'Base image: musl, BusyBox, CA certificates, time zones', license: 'MIT, GPL-2.0 and others' },
];
