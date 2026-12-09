// Phone Updates (m41, m42): built in the next step.
import type { ApiError } from '../../lib/api';
import type { UpdatesView } from '../../lib/updates';
import type { Actions } from './Updates';

export function MobileUpdates(_: { host: string; data?: UpdatesView; error?: ApiError; reload: () => void; filter: string; actions: Actions; running: Map<string, string> }) {
  return null;
}
