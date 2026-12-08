// The Docklet mark: the white whale with containers, on a transparent background (the app
// is dark-only). public/logo.png is drawn from docs/design/icon.png, as are the favicon and
// the app icons, which put the same whale on a dark tile.
export function Logo({ size = 24 }: { size?: number }) {
  return <img src="/logo.png" width={size} height={size} alt="" aria-hidden="true" draggable={false} />;
}
