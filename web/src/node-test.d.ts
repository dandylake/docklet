// The two Node built-ins licenses.test.ts uses to read package.json and go.mod.
// The UI has no Node types; this keeps tsc happy without adding @types/node.
declare module 'node:fs' {
  export function readFileSync(path: string, encoding: 'utf8'): string;
}
declare module 'node:path' {
  export function join(...parts: string[]): string;
}
