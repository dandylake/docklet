import { describe, it, expect } from 'vitest';
import { lineLevel } from './loglevel';

describe('lineLevel', () => {
  it.each([
    // ordinary lines that real images write to stderr
    '2026-12-07 10:02:37.914 UTC [1] LOG:  database system is ready to accept connections',
    '[Thu Dec 03 10:01:12 2026] [mpm_prefork:notice] AH00163: Apache/2.4.62 configured -- resuming normal operations',
    '2026/12/07 10:00:00 [notice] 1#1: start worker processes',
    'time=2026-12-07T10:00:00Z level=INFO msg="listening" addr=:8080',
    '{"level":"info","msg":"ready"}',
    '{"level":30,"msg":"ready"}',
    'INFO:     Uvicorn running on http://0.0.0.0:8000 (Press CTRL+C to quit)',
    '[2026-12-07 10:00:00 +0000] [1] [INFO] Starting gunicorn 23.0.0',
    '2026/12/07 10:00:00 server started',
    'I1207 10:00:00.000000       1 main.go:42] ready',
    // mentions of errors that aren't errors
    'processed 120 jobs, 0 errors',
    'GET /error.html HTTP/1.1 404',
    'level=info msg="retried after ERROR from upstream"',
    'Errors: none',
  ])('plain: %s', (line) => expect(lineLevel(line)).toBe(''));

  it.each([
    '2026-12-07 10:05:00.000 UTC [42] ERROR:  relation "users" does not exist',
    '2026-12-07 10:05:00.000 UTC [42] FATAL:  password authentication failed for user "app"',
    '[php:error] PHP Fatal error: Allowed memory size of 536870912 bytes exhausted',
    '2026/12/07 10:00:00 [error] 29#29: *1 connect() failed (111: Connection refused)',
    '2026/12/07 10:00:00 [emerg] 1#1: bind() to 0.0.0.0:80 failed',
    'time=2026-12-07T10:00:00Z level=ERROR msg="db down"',
    '{"level":"error","msg":"db down"}',
    '{"level":50,"msg":"db down"}',
    'ERROR:root:something broke',
    '2026-12-07T10:00:00.000Z ERROR 1 --- [main] o.s.boot.SpringApplication : Application run failed',
    '\x1b[31mERROR\x1b[0m db down',
    'E1207 10:00:00.000000       1 controller.go:99] sync failed',
    'Error: connect ECONNREFUSED 172.21.0.9:5672',
    'TypeError: Cannot read properties of undefined',
    'java.lang.NullPointerException: name',
    'Traceback (most recent call last):',
    'panic: runtime error: index out of range',
    'fatal error: runtime: out of memory',
  ])('error: %s', (line) => expect(lineLevel(line)).toBe('err'));

  it.each([
    '[php:warn] PHP Warning: Redis::connect(): connect() timeout',
    '2026-12-07 10:05:00.000 UTC [42] WARNING:  there is no transaction in progress',
    '2026/12/07 10:00:00 [warn] 1#1: conflicting server name',
    'level=warn msg="slow query"',
    '{"level":40,"msg":"slow"}',
    'W1207 10:00:00.000000       1 reflector.go:1] watch closed',
  ])('warning: %s', (line) => expect(lineLevel(line)).toBe('warn'));
});
