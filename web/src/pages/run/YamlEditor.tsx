// The compose.yaml box: a plain textarea over the same text drawn with the board's
// key colouring and its fill-ins (${NAME:-default}) marked, with line numbers. The
// box scrolls; the textarea grows with the text.
import { yamlParts } from '../../lib/run';
import { varParts } from '../../lib/templates';

export function YamlEditor({ value, onValue }: { value: string; onValue: (v: string) => void }) {
  const lines = value.split('\n');
  const count = Math.max(lines.length, 12);
  return (
    <div class="yamled">
      <div class="gutter" aria-hidden="true">
        {Array.from({ length: count }, (_, i) => i + 1).join('\n')}
      </div>
      <div class="code">
        <pre aria-hidden="true">
          {lines.map((l, i) => {
            const y = yamlParts(l);
            return (
              <div key={i}>
                <span class="i">{y.indent}</span>
                <span class="k">{y.key}</span>
                <span class="r">
                  {varParts(y.rest).map((p, j) =>
                    p.v ? (
                      <span key={j} class="v">
                        {p.t}
                      </span>
                    ) : (
                      p.t
                    ),
                  )}
                </span>
                {l === '' ? ' ' : null}
              </div>
            );
          })}
        </pre>
        <textarea
          aria-label="compose.yaml"
          value={value}
          wrap="off"
          spellcheck={false}
          autocapitalize="off"
          autocomplete="off"
          placeholder={'services:\n  web:\n    image: nginx:alpine\n    ports:\n      - "8080:80"'}
          onInput={(e) => onValue((e.target as HTMLTextAreaElement).value)}
        />
      </div>
    </div>
  );
}
