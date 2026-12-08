// Inline SVG icons taken from the design boards. All are decorative (aria-hidden);
// the control around them carries the label.
import type { JSX } from 'preact';

type P = { size?: number; class?: string; style?: string };

const stroke = (d: JSX.Element | JSX.Element[], width = 2) =>
  function Icon({ size = 14, ...rest }: P) {
    return (
      <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width={width} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" {...rest}>
        {d}
      </svg>
    );
  };

export const SearchIcon = stroke([<circle cx="11" cy="11" r="7" />, <path d="m20 20-3.5-3.5" />]);
export const FilterIcon = stroke(<path d="M4 6h16M7 12h10M10 18h4" />);
export const PlusIcon = stroke(<path d="M12 5v14M5 12h14" />, 2.2);
export const CloseIcon = stroke(<path d="M18 6 6 18M6 6l12 12" />);
export const ChevronDown = stroke(<path d="m6 9 6 6 6-6" />, 2.5);
export const ArrowDownIcon = stroke(<path d="M12 5v14m0 0-6-6m6 6 6-6" />, 2.2);
export const ExternalIcon = stroke(<path d="M8 16 16 8M9 8h7v7" />, 2);
export const ChevronRight = stroke(<path d="m9 6 6 6-6 6" />, 2.5);
export const ChevronLeft = stroke(<path d="m15 6-6 6 6 6" />, 2.2);
export const CheckIcon = stroke(<path d="M20 6 9 17l-5-5" />, 2.2);
export const CopyIcon = stroke([<rect x="9" y="9" width="12" height="12" rx="2" />, <path d="M5 15V5a2 2 0 0 1 2-2h10" />], 1.8);
export const DownloadIcon = stroke(<path d="M12 4v12m0 0-5-5m5 5 5-5M5 20h14" />, 1.8);
export const RefreshIcon = stroke([<path d="M20 11a8 8 0 1 0-2.3 5.7" />, <path d="M20 4v7h-7" />], 1.8);
export const AlertIcon = stroke([<path d="M12 3 2 21h20L12 3z" />, <path d="M12 10v5M12 18h.01" />], 1.8);
export const InfoIcon = stroke([<circle cx="12" cy="12" r="9" />, <path d="M12 11v5M12 8h.01" />], 1.8);
export const LockIcon = stroke([<rect x="4" y="11" width="16" height="10" rx="2" />, <path d="M8 11V7a4 4 0 0 1 8 0v4" />], 1.8);
export const EyeIcon = stroke([<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z" />, <circle cx="12" cy="12" r="3" />], 1.8);
export const EyeOffIcon = stroke([<path d="M3 3l18 18" />, <path d="M10.6 5.1A10 10 0 0 1 12 5c6.5 0 10 7 10 7a17 17 0 0 1-3.2 4.2M6.6 6.6A17 17 0 0 0 2 12s3.5 7 10 7a9.7 9.7 0 0 0 5.4-1.6" />, <path d="M9.9 9.9a3 3 0 0 0 4.2 4.2" />], 1.8);
export const TerminalIcon = stroke([<path d="m4 17 6-5-6-5" />, <path d="M12 19h8" />], 1.8);
export const BoxIcon = stroke([<path d="M21 8 12 3 3 8v8l9 5 9-5V8z" />, <path d="M3 8l9 5 9-5M12 13v8" />], 1.6);
export const LayersIcon = stroke([<path d="m12 3 9 5-9 5-9-5 9-5z" />, <path d="m3 13 9 5 9-5" />], 1.6);
export const DiskIcon = stroke([<ellipse cx="12" cy="6" rx="8" ry="3" />, <path d="M4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6" />, <path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />], 1.6);
export const NetworkIcon = stroke([<rect x="9" y="3" width="6" height="5" rx="1" />, <rect x="3" y="16" width="6" height="5" rx="1" />, <rect x="15" y="16" width="6" height="5" rx="1" />, <path d="M12 8v4M6 16v-2h12v2" />], 1.6);
export const PauseIcon = stroke(<path d="M9 5v14M15 5v14" />, 2.2);
export const PlayIcon = stroke(<path d="M7 5v14l11-7z" />, 1.8);

export function DotsIcon({ size = 14 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <circle cx="5" cy="12" r="1.8" />
      <circle cx="12" cy="12" r="1.8" />
      <circle cx="19" cy="12" r="1.8" />
    </svg>
  );
}

export function GearIcon({ size = 16 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z" />
    </svg>
  );
}

// Settings navigation and sessions (Settings board).
export const MenuLinesIcon = stroke(<path d="M4 6h16M4 12h16M4 18h10" />, 1.8);
export const ShieldIcon = stroke(<path d="M12 3l7 3v5c0 4.5-3 8.3-7 10-4-1.7-7-5.5-7-10V6z" />, 1.8);
export const HostsIcon = stroke(<path d="M3 5h18v6H3zM3 13h18v6H3zM7 8h.01M7 16h.01" />, 1.8);
export const ClockIcon = stroke(<path d="M12 7v5l3 2M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0z" />, 1.8);
export const LaptopIcon = stroke(<path d="M4 5h16v11H4zM2 19h20" />, 1.8);
export const PhoneIcon = stroke(<path d="M7 2h10v20H7zM11 18h2" />, 1.8);
// The mobile shell's tab bar, bell and Home.
export const HomeIcon = stroke(<path d="M3 11 12 4l9 7v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z" />, 1.8);
export const FolderIcon = stroke(<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />, 1.8);
export const MoreIcon = stroke(<path d="M5 12h.01M12 12h.01M19 12h.01" />, 2.6);
export const BellIcon = stroke(<path d="M6 8a6 6 0 1 1 12 0c0 7 3 8 3 8H3s3-1 3-8M10 20a2 2 0 0 0 4 0" />);
export const TrashIcon = stroke(<path d="M4 7h16M10 11v6M14 11v6M5 7l1 13h12l1-13M9 7V4h6v3" />);
// Phone pages (Mobile boards).
export function KebabIcon({ size = 18 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <circle cx="12" cy="5" r="1.8" />
      <circle cx="12" cy="12" r="1.8" />
      <circle cx="12" cy="19" r="1.8" />
    </svg>
  );
}
export function StopIcon({ size = 18 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
      <path d="M7 7h10v10H7z" />
    </svg>
  );
}
export const PencilIcon = stroke(<path d="M4 20h4L19 9l-4-4L4 16zM14 6l4 4" />, 1.8);
export const ArrowRightIcon = stroke(<path d="M5 12h14m0 0-6-6m6 6-6 6" />, 1.8);
export const PulseIcon = stroke(<path d="M4 12h4l3-8 4 16 3-8h2" />, 1.7);
export const UploadIcon = stroke(<path d="M12 20V8m0 0-5 5m5-5 5 5M5 4h14" />, 1.8);
export const SortIcon = stroke(<path d="M7 4v16m0 0-3-3m3 3 3-3M13 6h7M13 12h5M13 18h3" />, 1.8);
export const UndoIcon = stroke(<path d="M9 14 4 9l5-5M4 9h11a5 5 0 0 1 0 10h-3" />);
export const RedoIcon = stroke(<path d="m15 14 5-5-5-5M20 9H9a5 5 0 0 0 0 10h3" />);
export const KeyboardDownIcon = stroke(<path d="M4 6h16v9H4zM7 9h.01M11 9h.01M15 9h.01M8 12h8M10 19l2 2 2-2" />);
export const ArchiveIcon = stroke(<path d="M5 3h14v18H5zM12 3v2M12 7v2M12 11v2M10 15h4v3h-4z" />, 1.8);
export const FileIcon = stroke(<path d="M6 3h8l4 4v14H6zM14 3v4h4M9 13h6M9 17h6" />, 1.8);
export const CodeFileIcon = stroke(<path d="M6 3h8l4 4v14H6zM14 3v4h4M10.5 12 9 14l1.5 2M13.5 12l1.5 2-1.5 2" />, 1.8);
// Search results (boards Search results, Mobile · Search).
export const ListIcon = stroke(<path d="M4 6h16M4 12h16M4 18h16" />, 1.8);
export const BindMountIcon = stroke(<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM9 13h6M13 11l2 2-2 2" />, 1.8);
export const TemplateIcon = stroke(<path d="M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 16.5h7M16.5 13v7" />, 1.8);
export const HistoryIcon = stroke(<path d="M3 12a9 9 0 1 0 3-6.7L3 8M3 3v5h5M12 7v5l3 2" />, 2);
export const PlainFileIcon = stroke(<path d="M14 3H6a1 1 0 0 0-1 1v16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V8zM14 3v5h5" />, 1.8);
