// An on/off switch, as on the Files board's "Hidden files". lg is Settings' 36×20.
export function Switch(props: { on: boolean; onChange: (on: boolean) => void; label: string; disabled?: boolean; lg?: boolean }) {
  return (
    <button
      type="button"
      role="switch"
      class={props.lg ? 'switch lg' : 'switch'}
      aria-checked={props.on}
      aria-label={props.label}
      disabled={props.disabled}
      onClick={() => props.onChange(!props.on)}
    >
      <span />
    </button>
  );
}
