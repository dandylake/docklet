import { describe, it, expect } from 'vitest';
import { cancelledBody, cancelledTitle, failedTitle, type Job } from './jobs';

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

describe('deploy jobs', () => {
  const deploy = (title: string, mode: string): Job => ({ ...job(title, { mode }), kind: 'deploy' });
  it('say what failed', () => {
    expect(failedTitle(deploy('Running web', 'run'))).toBe("Couldn't run web");
    expect(failedTitle(deploy('Deploying media', 'compose'))).toBe("Couldn't deploy media");
    expect(failedTitle(deploy('Redeploying media', 'redeploy'))).toBe("Couldn't redeploy media");
    expect(failedTitle(job('Pulling nginx:1.27'))).toBe("Couldn't pull nginx:1.27");
    expect(failedTitle(job('Pruning unused data'))).toBe('Pruning unused data failed');
  });
  it('say what a cancel may have left', () => {
    expect(cancelledTitle(deploy('Deploying media', 'compose'))).toBe('Cancelled deploying media');
    expect(cancelledBody(deploy('Deploying media', 'compose'))).toBe('Some containers may have started.');
    expect(cancelledBody(deploy('Redeploying media', 'redeploy'))).toBe('Some containers may have started.');
    expect(cancelledBody(deploy('Running web', 'run'))).toBeUndefined();
  });
});
