// Monaco, bundled and loaded only when the editor first opens (decision 1 in
// docs/PLAN-M2.md): the editor core, the features the board uses (find and replace,
// multi-cursor, folding, the diff view) and plain syntax highlighting. No language
// services, so there's one small worker, served from Docklet like everything else.
import * as monaco from 'monaco-editor/editor/editor.api';
import EditorWorker from 'monaco-editor/editor/editor.worker?worker';

import 'monaco-editor/features/codicon/register';
import 'monaco-editor/features/find/register';
import 'monaco-editor/features/multicursor/register';
import 'monaco-editor/features/folding/register';
import 'monaco-editor/features/bracketMatching/register';
import 'monaco-editor/features/comment/register';
import 'monaco-editor/features/contextmenu/register';
import 'monaco-editor/features/clipboard/register';
import 'monaco-editor/features/cursorUndo/register';
import 'monaco-editor/features/diffEditor/register';
import 'monaco-editor/features/linesOperations/register';
import 'monaco-editor/features/wordOperations/register';
import 'monaco-editor/features/wordPartOperations/register';
import 'monaco-editor/features/indentation/register';
import 'monaco-editor/features/gotoLine/register';
import 'monaco-editor/features/hover/register';
import 'monaco-editor/features/readOnlyMessage/register';
import 'monaco-editor/features/caretOperations/register';
import 'monaco-editor/features/smartSelect/register';
import 'monaco-editor/features/lineSelection/register';
import 'monaco-editor/features/unicodeHighlighter/register';
import 'monaco-editor/features/unusualLineTerminators/register';
import 'monaco-editor/features/wordHighlighter/register';
import 'monaco-editor/features/toggleTabFocusMode/register';
import 'monaco-editor/features/dnd/register';

// Highlighting for the picker's languages; each loads its own small chunk when used.
import 'monaco-editor/languages/definitions/yaml/register';
import 'monaco-editor/languages/definitions/shell/register';
import 'monaco-editor/languages/definitions/dockerfile/register';
import 'monaco-editor/languages/definitions/ini/register';
import 'monaco-editor/languages/definitions/html/register';
import 'monaco-editor/languages/definitions/css/register';
import 'monaco-editor/languages/definitions/scss/register';
import 'monaco-editor/languages/definitions/less/register';
import 'monaco-editor/languages/definitions/javascript/register';
import 'monaco-editor/languages/definitions/typescript/register';
import 'monaco-editor/languages/definitions/python/register';
import 'monaco-editor/languages/definitions/go/register';
import 'monaco-editor/languages/definitions/markdown/register';
import 'monaco-editor/languages/definitions/xml/register';
import 'monaco-editor/languages/definitions/sql/register';
import 'monaco-editor/languages/definitions/php/register';
import 'monaco-editor/languages/definitions/ruby/register';
import 'monaco-editor/languages/definitions/rust/register';
import 'monaco-editor/languages/definitions/java/register';
import 'monaco-editor/languages/definitions/kotlin/register';
import 'monaco-editor/languages/definitions/cpp/register';
import 'monaco-editor/languages/definitions/csharp/register';
import 'monaco-editor/languages/definitions/lua/register';
import 'monaco-editor/languages/definitions/perl/register';
import 'monaco-editor/languages/definitions/powershell/register';
import 'monaco-editor/languages/definitions/bat/register';
import 'monaco-editor/languages/definitions/hcl/register';
import 'monaco-editor/languages/definitions/graphql/register';
import 'monaco-editor/languages/definitions/protobuf/register';
import 'monaco-editor/languages/definitions/swift/register';
import 'monaco-editor/languages/definitions/dart/register';
import 'monaco-editor/languages/definitions/elixir/register';
import 'monaco-editor/languages/definitions/r/register';

(self as unknown as { MonacoEnvironment: monaco.Environment }).MonacoEnvironment = {
  getWorker: () => new EditorWorker(),
};

// JSON's highlighting normally comes with its language service (and a worker of its
// own); a plain tokenizer is enough here.
monaco.languages.register({ id: 'json', extensions: ['.json'], aliases: ['JSON'] });
monaco.languages.setLanguageConfiguration('json', {
  brackets: [
    ['{', '}'],
    ['[', ']'],
  ],
  autoClosingPairs: [
    { open: '{', close: '}' },
    { open: '[', close: ']' },
    { open: '"', close: '"', notIn: ['string'] },
  ],
});
monaco.languages.setMonarchTokensProvider('json', {
  tokenizer: {
    root: [
      [/"(?:[^"\\]|\\.)*"(?=\s*:)/, 'type'],
      [/"(?:[^"\\]|\\.)*"/, 'string'],
      [/-?\d+(\.\d+)?([eE][+-]?\d+)?/, 'number'],
      [/\b(true|false|null)\b/, 'keyword'],
      [/\/\/.*$/, 'comment'],
      [/\/\*/, 'comment', '@comment'],
      [/[{}[\],:]/, 'delimiter'],
    ],
    comment: [
      [/\*\//, 'comment', '@pop'],
      [/./, 'comment'],
    ],
  },
});

// Nginx isn't among Monaco's languages: directives, blocks, variables, strings.
monaco.languages.register({ id: 'nginx', aliases: ['Nginx'] });
monaco.languages.setLanguageConfiguration('nginx', {
  comments: { lineComment: '#' },
  brackets: [['{', '}']],
  autoClosingPairs: [
    { open: '{', close: '}' },
    { open: '"', close: '"' },
    { open: "'", close: "'" },
  ],
});
monaco.languages.setMonarchTokensProvider('nginx', {
  tokenizer: {
    root: [
      [/#.*$/, 'comment'],
      [/^\s*[a-z_][\w]*/, 'keyword'],
      [/[{};]/, 'delimiter'],
      { include: '@values' },
    ],
    values: [
      [/"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'/, 'string'],
      [/\$\{?\w+\}?/, 'variable'],
      [/\b\d+[kmgsdhwy]?\b/i, 'number'],
      [/\b(on|off)\b/, 'constant'],
    ],
  },
});

// The board's colors: the panel's dark background, keys blue, strings green,
// numbers amber, comments grey italic, directives violet.
monaco.editor.defineTheme('docklet', {
  base: 'vs-dark',
  inherit: true,
  rules: [
    { token: '', foreground: 'D5D8DE' },
    { token: 'comment', foreground: '6B7280', fontStyle: 'italic' },
    { token: 'string', foreground: '8FD3A8' },
    { token: 'number', foreground: 'F2C46D' },
    { token: 'constant', foreground: 'F2C46D' },
    { token: 'keyword', foreground: 'C9A7F5' },
    { token: 'type', foreground: 'A9C3FF' },
    { token: 'tag', foreground: 'F08D9A' },
    { token: 'metatag', foreground: 'F08D9A' },
    { token: 'attribute.name', foreground: 'A9C3FF' },
    { token: 'attribute.value', foreground: '8FD3A8' },
    { token: 'variable', foreground: 'F2C46D' },
    { token: 'delimiter', foreground: 'C4C8CF' },
    { token: 'operators', foreground: 'C4C8CF' },
    { token: 'regexp', foreground: 'F08D9A' },
  ],
  colors: {
    'editor.background': '#0E0F12',
    'editor.foreground': '#D5D8DE',
    'editorLineNumber.foreground': '#4A4F59',
    'editorLineNumber.activeForeground': '#C4C8CF',
    'editor.lineHighlightBackground': '#16181D',
    'editor.lineHighlightBorder': '#00000000',
    'editor.selectionBackground': '#4C82FB55',
    'editor.inactiveSelectionBackground': '#4C82FB2A',
    'editor.findMatchBackground': '#F5A52466',
    'editor.findMatchHighlightBackground': '#F5A5241A',
    'editorCursor.foreground': '#E8EAED',
    'editorWhitespace.foreground': '#2C2F36',
    'editorIndentGuide.background1': '#1E2025',
    'editorIndentGuide.activeBackground1': '#2C2F36',
    'editorWidget.background': '#1B1D22',
    'editorWidget.border': '#2C2F36',
    'editorHoverWidget.background': '#1B1D22',
    'editorHoverWidget.border': '#2C2F36',
    'input.background': '#0A0B0D',
    'input.border': '#2C2F36',
    'inputOption.activeBorder': '#4C82FB',
    'focusBorder': '#4C82FB',
    'minimap.background': '#0E0F12',
    'scrollbarSlider.background': '#2C2F3699',
    'scrollbarSlider.hoverBackground': '#4A4F59AA',
    'scrollbarSlider.activeBackground': '#4A4F59',
    'editorGutter.addedBackground': '#2EBD85',
    'editorGutter.modifiedBackground': '#2EBD85',
    'editorGutter.deletedBackground': '#F0616D',
    'diffEditor.insertedTextBackground': '#2EBD8526',
    'diffEditor.removedTextBackground': '#F0616D26',
    'diffEditor.insertedLineBackground': '#2EBD8514',
    'diffEditor.removedLineBackground': '#F0616D14',
    'menu.background': '#1B1D22',
    'menu.foreground': '#C4C8CF',
    'menu.selectionBackground': '#26282D',
    'menu.separatorBackground': '#2C2F36',
  },
});

export { monaco };
