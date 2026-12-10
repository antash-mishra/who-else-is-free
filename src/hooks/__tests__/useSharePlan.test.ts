import { Share } from 'react-native';

import { act, renderHook } from '@testing-library/react-native';

import { ApiError } from '@api/errors';
import { createPlanShareLink } from '@api/share';
import {
  resetPlanShareLinkCache,
  SHARE_PLAN_ERROR,
  SHARE_PLAN_UNAVAILABLE_ERROR,
  SharePlanTarget,
  useSharePlan,
} from '@hooks/useSharePlan';
import { trackEvent } from '@services/analytics';
import { triggerHaptic } from '@services/haptics';

jest.mock('@api/share', () => ({ createPlanShareLink: jest.fn() }));
jest.mock('@services/analytics', () => ({ trackEvent: jest.fn(() => Promise.resolve()) }));
jest.mock('@services/haptics', () => ({ triggerHaptic: jest.fn() }));
const mockAuth = { token: 'token' as string | null, authFetch: jest.fn() };
jest.mock('@context/AuthContext', () => ({ useAuth: () => mockAuth }));

const mockCreateLink = jest.mocked(createPlanShareLink);
const mockTrack = jest.mocked(trackEvent);
const url = 'https://weifapp.com/p/x7Kq2m9P/sunday-walk-and-talk';
const target: SharePlanTarget = {
  id: '42',
  title: 'Sunday walk and talk',
  scheduledAt: new Date(2025, 11, 14, 7, 0).toISOString(),
  isParticipant: true,
  analyticsParams: { group_type: 'Group', age_range_bucket: '20s_30s' },
};

describe('useSharePlan', () => {
  let shareSpy: jest.SpyInstance;

  beforeEach(() => {
    jest.clearAllMocks();
    resetPlanShareLinkCache();
    mockCreateLink.mockResolvedValue({ code: 'x7Kq2m9P', url });
    shareSpy = jest
      .spyOn(Share, 'share')
      .mockResolvedValue({ action: Share.sharedAction, activityType: 'net.whatsapp.WhatsApp' });
  });

  afterEach(() => shareSpy.mockRestore());

  it('shares the message with the link inside it and records the funnel', async () => {
    const { result } = renderHook(() => useSharePlan());
    await act(() => result.current.sharePlan(target, { entry: 'header' }));

    expect(triggerHaptic).toHaveBeenCalledWith('light');
    expect(mockCreateLink).toHaveBeenCalledWith('42', {
      token: 'token',
      fetchImpl: mockAuth.authFetch,
    });
    expect(shareSpy).toHaveBeenCalledWith({
      message: `Join me for Sunday walk and talk on Sun 14 Dec, 7 AM\n${url}`,
    });
    expect(mockTrack).toHaveBeenNthCalledWith(1, 'plan_share_open', {
      group_type: 'Group',
      age_range_bucket: '20s_30s',
      entry: 'header',
    });
    expect(mockTrack).toHaveBeenNthCalledWith(2, 'plan_share_complete', {
      group_type: 'Group',
      age_range_bucket: '20s_30s',
      entry: 'header',
      activity_type: 'net.whatsapp.WhatsApp',
    });
    expect(result.current.shareError).toBeNull();
  });

  it('does not record completion when the share sheet is dismissed', async () => {
    shareSpy.mockResolvedValueOnce({ action: Share.dismissedAction });
    const { result } = renderHook(() => useSharePlan());
    await act(() => result.current.sharePlan(target, { entry: 'post_create' }));
    expect(mockTrack).toHaveBeenCalledTimes(1);
    expect(mockTrack).toHaveBeenCalledWith('plan_share_open', expect.anything());
  });

  it('reuses one link per plan for the session', async () => {
    const { result } = renderHook(() => useSharePlan());
    await act(() => result.current.sharePlan(target, { entry: 'header' }));
    await act(() => result.current.sharePlan(target, { entry: 'menu', haptic: false }));
    expect(mockCreateLink).toHaveBeenCalledTimes(1);
    expect(shareSpy).toHaveBeenCalledTimes(2);
    expect(triggerHaptic).toHaveBeenCalledTimes(1);
  });

  it('waits for the caller before presenting, while the link loads', async () => {
    let release!: () => void;
    const ready = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { result } = renderHook(() => useSharePlan());
    let pending!: Promise<void>;
    act(() => {
      pending = result.current.sharePlan(target, { entry: 'menu', waitUntilReady: ready });
    });
    expect(mockCreateLink).toHaveBeenCalledTimes(1);
    await act(async () => {
      await Promise.resolve();
    });
    expect(shareSpy).not.toHaveBeenCalled();
    await act(async () => {
      release();
      await pending;
    });
    expect(shareSpy).toHaveBeenCalledTimes(1);
  });

  it('ignores taps while a share is in flight', async () => {
    const { result } = renderHook(() => useSharePlan());
    await act(async () => {
      await Promise.all([
        result.current.sharePlan(target, { entry: 'header' }),
        result.current.sharePlan(target, { entry: 'header' }),
      ]);
    });
    expect(shareSpy).toHaveBeenCalledTimes(1);
  });

  it('shows friendly copy on failure and retries the link on the next tap', async () => {
    mockCreateLink.mockRejectedValueOnce(new ApiError('database is locked', 500));
    const { result } = renderHook(() => useSharePlan());
    await act(() => result.current.sharePlan(target, { entry: 'header' }));
    expect(result.current.shareError).toBe(SHARE_PLAN_ERROR);
    expect(shareSpy).not.toHaveBeenCalled();

    act(() => result.current.clearShareError());
    expect(result.current.shareError).toBeNull();

    await act(() => result.current.sharePlan(target, { entry: 'header' }));
    expect(mockCreateLink).toHaveBeenCalledTimes(2);
    expect(shareSpy).toHaveBeenCalledTimes(1);
  });

  it('says the plan is gone when the server no longer finds it', async () => {
    mockCreateLink.mockRejectedValueOnce(new ApiError('Not found', 404));
    const { result } = renderHook(() => useSharePlan());
    await act(() => result.current.sharePlan(target, { entry: 'header' }));
    expect(result.current.shareError).toBe(SHARE_PLAN_UNAVAILABLE_ERROR);
  });
});
