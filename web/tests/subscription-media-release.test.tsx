import { expect, test } from 'bun:test';
import { renderToStaticMarkup } from 'react-dom/server';
import { MediaApprovalEditor } from '../src/components/MediaApprovalEditor';
import { StudioImageSettings } from '../src/components/StudioImageSettings';
import { normalizeMediaApproval, mediaApprovalSourceError } from '../src/lib/media-approval';
import { normalizeStudioImageOptions, studioImageSources } from '../src/lib/studio-image-settings';
import { normalizeStudioVideoOptions, studioVideoSources } from '../src/lib/studio-video';

const subscriptions = ['openai-subscription', 'xai-subscription'];

test('fallback media choices exclude subscription routes while preserving API and account choices', () => {
  expect(studioImageSources.map(source => source.id)).toEqual(expect.arrayContaining(['openai-api', 'xai-api', 'gemini-api', 'glowbom-api']));
  expect(studioVideoSources.map(source => source.id)).toEqual(expect.arrayContaining(['xai-api', 'veo-api']));
  expect(studioImageSources.some(source => subscriptions.includes(source.id))).toBe(false);
  expect(studioVideoSources.some(source => subscriptions.includes(source.id))).toBe(false);
  const html = renderToStaticMarkup(<MediaApprovalEditor approval={{ id: 'release-review', title: 'Review', message: '', items: [
    { id: 'image', mediaType: 'image', provider: '', prompt: 'A landscape', sourceId: 'openai-api' },
    { id: 'video', mediaType: 'video', provider: '', prompt: 'Slow pan', sourceId: 'xai-api', fromKey: 'image' },
  ] }} busy={false} onRespond={async () => true} />);
  for (const sourceId of subscriptions) expect(html).not.toContain(`value="${sourceId}"`);
});

test('saved subscription approvals retain their prompts and selections but cannot pass source checks', () => {
  const approval = normalizeMediaApproval({ id: 'saved-review', items: [
    { id: 'image', mediaType: 'image', prompt: 'Keep this image prompt', sourceId: 'openai-subscription', modelID: 'gpt-image-2' },
    { id: 'video', mediaType: 'video', prompt: 'Keep this video prompt', sourceId: 'xai-subscription', modelID: 'grok-imagine-video-1.5', fromKey: 'image', durationSeconds: 11, resolution: '1080p', aspectRatio: '9:16' },
  ] })!;
  expect(approval.items[0]).toMatchObject({ sourceId: 'openai-subscription', prompt: 'Keep this image prompt' });
  expect(approval.items[1]).toMatchObject({ sourceId: 'xai-subscription', prompt: 'Keep this video prompt', durationSeconds: 11, resolution: '1080p' });
  for (const item of approval.items) expect(mediaApprovalSourceError(item, [], {}, true, [])).toContain('unavailable');
  const html = renderToStaticMarkup(<MediaApprovalEditor approval={approval} busy={false} onRespond={async () => true} />);
  for (const sourceId of subscriptions) expect(html).toContain(`<option value="${sourceId}" disabled="" selected="">${sourceId} (unavailable)</option>`);
  expect(html).toContain('Keep this image prompt');
  expect(html).toContain('Keep this video prompt');
});

test('unavailable image selections offer another provider instead of asking for subscription sign-in', () => {
  for (const sourceId of subscriptions) {
    const html = renderToStaticMarkup(<StudioImageSettings options={{ sourceId, modelId: 'saved-model', aspectRatio: '1:1', resolution: '', quality: '' }} onChange={() => {}} onRefresh={() => {}} />);
    expect(html).toContain('This image source is unavailable. Choose another provider. Your prompt is kept.');
    expect(html).not.toContain('Sign in to ChatGPT');
    expect(html).toContain(`<option value="${sourceId}" disabled="" selected="">`);
  }
});

test('saved Grok video options never become a new paid API selection', () => {
  expect(normalizeStudioVideoOptions({ sourceId: 'xai-subscription', modelId: 'grok-imagine-video-1.5', resolution: '1080p', durationSeconds: 11, aspectRatio: '9:16' })).toEqual({
    sourceId: 'xai-subscription', modelId: 'grok-imagine-video-1.5', resolution: '1080p', durationSeconds: 11, aspectRatio: '9:16',
  });
});


test('incomplete saved subscription image settings require a new provider choice', () => {
  for (const sourceId of subscriptions) {
    expect(normalizeStudioImageOptions({ sourceId })).toEqual({ sourceId, modelId: '', aspectRatio: '', resolution: '', quality: '' });
    expect(normalizeStudioImageOptions({ sourceId, modelId: 'saved-model', aspectRatio: '9:16' })).toMatchObject({ sourceId, modelId: 'saved-model', aspectRatio: '9:16' });
  }
});
