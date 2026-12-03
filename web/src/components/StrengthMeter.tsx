// Password strength for the setup and change-password forms. The server only
// enforces the 12-character minimum; this guides people toward long passphrases.

export interface Strength {
  bars: 1 | 2 | 3 | 4;
  word: string;
  tone: 'red' | 'amber' | 'green';
}

const COMMON = /(password|passw0rd|docklet|qwerty|azerty|letmein|welcome|admin|123456|abcdef|iloveyou)/i;

export function strength(pw: string, minLen = 12): Strength {
  const n = [...pw].length;
  if (n < minLen) return { bars: 1, word: n ? `Too short · ${n} of ${minLen} characters` : `At least ${minLen} characters`, tone: 'red' };
  const unique = new Set(pw.toLowerCase()).size;
  if (unique < 5 || COMMON.test(pw) || /^(.{1,3})\1+$/.test(pw)) return { bars: 1, word: `Easy to guess · ${n} characters`, tone: 'amber' };
  if (n < 16) return { bars: 2, word: `Fair · ${n} characters`, tone: 'amber' };
  if (n < 24) return { bars: 3, word: `Strong · ${n} characters`, tone: 'green' };
  return { bars: 4, word: `Very strong · ${n} characters`, tone: 'green' };
}

export function StrengthMeter({ password, minLen }: { password: string; minLen?: number }) {
  const s = strength(password, minLen);
  const color = `var(--${s.tone})`;
  return (
    <div class="meter" aria-live="polite">
      <div class="bars" aria-hidden="true">
        {[1, 2, 3, 4].map((i) => (
          <span key={i} style={password && i <= s.bars ? `background: ${color}` : undefined} />
        ))}
      </div>
      <span class="word" style={`color: ${password ? color : 'var(--muted)'}`}>
        {s.word}
      </span>
    </div>
  );
}
