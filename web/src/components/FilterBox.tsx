import { CloseIcon, FilterIcon } from './icons';

/** The search-shaped filter input on list pages. Esc clears it. */
export function FilterBox(props: { label: string; placeholder: string; value: string; onValue: (v: string) => void; style?: string }) {
  return (
    <label class="filterbox" style={props.style}>
      <FilterIcon />
      <input
        aria-label={props.label}
        placeholder={props.placeholder}
        value={props.value}
        onInput={(e) => props.onValue((e.target as HTMLInputElement).value)}
        onKeyDown={(e) => e.key === 'Escape' && props.value && (e.stopPropagation(), props.onValue(''))}
      />
      {props.value ? (
        <button type="button" aria-label="Clear filter" onClick={() => props.onValue('')}>
          <CloseIcon size={12} />
        </button>
      ) : null}
    </label>
  );
}
