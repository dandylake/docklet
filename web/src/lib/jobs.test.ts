import { describe, it, expect } from 'vitest';
import { cancelledBody, cancelledTitle, type Job } from './jobs';

const job = (title: string, result?: Job['result']): Job => ({ id: '1', host: 'local', kind: 'pull', title, quiet: false, state: 'cancelled', progress: 0, started: 0, result });

describe('cancelled jobs', () => {
  it('say what stopped', () => {
    expect(cancelledTitle(job('Pulling nginx:1.27'))).toBe('Cancelled pulling nginx:1.27');
    expect(cancelledTitle(job('Pulling 3 images'))).toBe('Cancelled pulling 3 images');
    expect(cancelledTitle(job('Pruning unused data'))).toBe('Cancelled: Pruning unused data');
  });

  it('count the images pulled before a multi-image pull stopped', () => {
    expect(cancelledBody(job('Pulling nginx:1.27', { refs: ['nginx:1.27'], updated: [], current: [] }))).toBeUndefined();
    expect(cancelledBody(job('Pulling 3 images', { refs: ['a', 'b', 'c'], updated: ['a'], current: ['b'] }))).toBe('2 of 3 were pulled before it stopped.');
    expect(cancelledBody(job('Pulling 3 images', { refs: ['a', 'b', 'c'], updated: null, current: null }))).toBe('None were pulled.');
  });
});
