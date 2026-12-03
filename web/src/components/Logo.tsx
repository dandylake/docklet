// The "Prompt" icon (option 06): blue chevron, white cursor bar, green container block.
export function Logo({ size = 24 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 64 64" aria-hidden="true">
      <path d="M14 0h36a14 14 0 0 1 14 14v36a14 14 0 0 1-14 14H14A14 14 0 0 1 0 50V14A14 14 0 0 1 14 0z" fill="#0A0B0D" />
      <rect x="1" y="1" width="62" height="62" rx="13" fill="none" stroke="#2C2F36" stroke-width="2" />
      <path d="M16 24l9 8-9 8" fill="none" stroke="#4C82FB" stroke-width="4.5" stroke-linecap="round" stroke-linejoin="round" />
      <rect x="30" y="38" width="18" height="4.5" rx="2.25" fill="#FFFFFF" />
      <rect x="36" y="15" width="14" height="11" rx="2.5" fill="#2EBD85" />
    </svg>
  );
}
