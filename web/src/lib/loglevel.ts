// A log line's severity, read from the line itself. The stream it came on says
// nothing about it: Postgres, nginx, Apache, Go's log and slog, Python's logging and
// many more write ordinary lines to stderr.

export type LogLevel = 'err' | 'warn' | '';

const LEVELS: Record<string, LogLevel> = {
  error: 'err', err: 'err', fatal: 'err', panic: 'err', crit: 'err', critical: 'err',
  emerg: 'err', emergency: 'err', alert: 'err', severe: 'err',
  warn: 'warn', warning: 'warn',
  // Pino's numeric levels
  '60': 'err', '50': 'err', '40': 'warn',
};

const ANSI = /\x1b\[[0-9;]*m/g;
// level=error, lvl=WARN, severity: "ERROR", "level":"error", "level":50
const KEYED = /(?:^|[\s{,"])(?:level|lvl|severity|loglevel)"?\s*[=:]\s*"?(\w+)/i;
// [error] [php:warn] [mpm_prefork:notice] [INFO] <error>
const TAGGED = /[[<](?:[\w-]+:)?(error|err|fatal|panic|crit|critical|emerg|alert|severe|warn|warning|notice|info|debug|trace)[\]>]/i;
// klog: E1207 10:00:00.000000 …
const KLOG = /^([EFWID])\d{4} \d\d:\d\d:/;
// ERROR, WARN, INFO … as a word in capitals; the first one in the line is its level.
const WORD = /\b(ERROR|ERR|FATAL|PANIC|CRIT|CRITICAL|EMERG|SEVERE|WARN|WARNING|INFO|NOTICE|DEBUG|TRACE)\b/;
// An exception or crash at the start of a line.
const CRASH = /^\s*(?:Traceback \(most recent call last\)|Exception in thread\b|Uncaught\b|panic:|fatal error:|(?:[\w$]+\.)*\w*(?:Error|Exception)(?::|$))/;

/** The line's severity: 'err', 'warn', or '' for anything else or when it can't tell. */
export function lineLevel(text: string): LogLevel {
  const s = text.includes('\x1b') ? text.replace(ANSI, '') : text;
  const k = KLOG.exec(s);
  if (k) return k[1] === 'E' || k[1] === 'F' ? 'err' : k[1] === 'W' ? 'warn' : '';
  const m = KEYED.exec(s) ?? TAGGED.exec(s) ?? WORD.exec(s);
  if (m) return LEVELS[m[1].toLowerCase()] ?? '';
  return CRASH.test(s) ? 'err' : '';
}
