// File-type icons from board 08: folders blue, archives and secrets amber, images
// green, code light blue, other files grey.
import type { FileKind } from '../../lib/files';

const P = {
  folder: 'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  file: 'M6 3h8l5 5v13H6zM14 3v5h5',
  zip: 'M6 3h8l5 5v13H6zM14 3v5h5M10 6h2M10 9h2M10 12h2M10 15h2v3h-2z',
  img: 'M5 4h14v16H5zM8 15l3-3 3 3 2-2 3 3M9 9h.01',
  code: 'M6 3h8l5 5v13H6zM14 3v5h5M10 13l-2 2 2 2M14 13l2 2-2 2',
  lock: 'M6 3h8l5 5v13H6zM14 3v5h5M10 15h5v4h-5zM11 15v-2a1.5 1.5 0 0 1 3 0v2',
  media: 'M6 3h8l5 5v13H6zM14 3v5h5M10 12v6l5-3z',
  link: 'M6 3h8l5 5v13H6zM14 3v5h5M9 15h6M13 13l2 2-2 2',
};

const LOOK: Record<FileKind, [string, string, string]> = {
  folder: [P.folder, 'var(--blue)', 'rgba(76,130,251,0.18)'],
  archive: [P.zip, 'var(--amber)', 'none'],
  image: [P.img, 'var(--green)', 'none'],
  media: [P.media, 'var(--green)', 'none'],
  code: [P.code, '#A9C3FF', 'none'],
  secret: [P.lock, 'var(--amber)', 'none'],
  file: [P.file, 'var(--text-2)', 'none'],
  link: [P.link, 'var(--muted)', 'none'],
};

export function FileIcon({ kind, size = 18 }: { kind: FileKind; size?: number }) {
  const [d, stroke, fill] = LOOK[kind];
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill={fill} stroke={stroke} stroke-width="1.6" stroke-linejoin="round" aria-hidden="true" style="flex: none">
      <path d={d} />
    </svg>
  );
}
