import { Linking } from 'react-native';

import { act, renderHook } from '@testing-library/react-native';

import {
  resetPlanLinkCaptureForTests,
  usePendingPlanLinkOpener,
  usePlanLinkCapture,
} from '@hooks/usePlanLinks';
import {
  hasPendingPlanLink,
  openPlanLink,
  queuePlanLink,
  queuePlanLinkUrl,
  resetPlanLinksForTests,
  takePendingPlanLink,
} from '@navigation/planLinks';
import { consumeInstallReferrerPlanCode } from '@services/installReferrer';

let mockTransitionComplete = false;

jest.mock('@context/BloomContext', () => ({
  useBloom: () => ({ transitionComplete: mockTransitionComplete }),
}));
jest.mock('@services/installReferrer', () => ({
  consumeInstallReferrerPlanCode: jest.fn(),
}));
jest.mock('@navigation/planLinks', () => {
  const actual = jest.requireActual('@navigation/planLinks');
  return {
    ...actual,
    openPlanLink: jest.fn(() => Promise.resolve({ state: 'unavailable', code: 'x' })),
  };
});
jest.mock('@api/sharedPlan', () => ({
  fetchSharedPlan: jest.fn(() => Promise.resolve({ state: 'unavailable', code: 'x' })),
}));

const mockConsumeReferrer = consumeInstallReferrerPlanCode as jest.Mock;
const mockOpenPlanLink = openPlanLink as jest.Mock;
let urlListener: ((event: { url: string }) => void) | undefined;
const removeListener = jest.fn();

const flush = async () => {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
    await Promise.resolve();
  });
};

beforeEach(() => {
  jest.clearAllMocks();
  resetPlanLinkCaptureForTests();
  resetPlanLinksForTests();
  mockTransitionComplete = false;
  urlListener = undefined;
  mockConsumeReferrer.mockResolvedValue(null);
  jest.spyOn(Linking, 'getInitialURL').mockResolvedValue(null);
  jest.spyOn(Linking, 'addEventListener').mockImplementation((_type, listener) => {
    urlListener = listener as (event: { url: string }) => void;
    return { remove: removeListener } as unknown as ReturnType<typeof Linking.addEventListener>;
  });
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('usePlanLinkCapture', () => {
  it('queues the launch URL once per JS session', async () => {
    (Linking.getInitialURL as jest.Mock).mockResolvedValue('https://weifapp.com/p/x7Kq2m/walk');
    const first = renderHook(() => usePlanLinkCapture());
    await flush();

    expect(takePendingPlanLink()).toMatchObject({ code: 'x7Kq2m', via: 'link' });

    first.unmount();
    renderHook(() => usePlanLinkCapture());
    await flush();
    expect(hasPendingPlanLink()).toBe(false);
  });

  it('captures a new initial URL when an Android Activity is recreated in the same JS process', async () => {
    (Linking.getInitialURL as jest.Mock).mockResolvedValueOnce(null);
    const first = renderHook(() => usePlanLinkCapture());
    await flush();
    expect(hasPendingPlanLink()).toBe(false);
    first.unmount();

    (Linking.getInitialURL as jest.Mock).mockResolvedValueOnce('https://weifapp.com/p/recreate1');
    renderHook(() => usePlanLinkCapture());
    await flush();
    expect(takePendingPlanLink()).toMatchObject({ code: 'recreate1', via: 'link' });
  });

  it('queues links tapped while the app runs', async () => {
    const { unmount } = renderHook(() => usePlanLinkCapture());
    await flush();

    act(() => urlListener?.({ url: 'https://weifapp.com/p/abcd1234' }));
    expect(takePendingPlanLink()).toMatchObject({ code: 'abcd1234', via: 'link' });

    act(() => urlListener?.({ url: 'https://weifapp.com/help' }));
    expect(hasPendingPlanLink()).toBe(false);

    unmount();
    expect(removeListener).toHaveBeenCalled();
  });

  it('queues the install referrer plan when no link launched the app', async () => {
    mockConsumeReferrer.mockResolvedValue('ref12345');
    renderHook(() => usePlanLinkCapture());
    await flush();

    expect(takePendingPlanLink()).toMatchObject({ code: 'ref12345', via: 'install_referrer' });
  });

  it('prefers the tapped link over the install referrer', async () => {
    (Linking.getInitialURL as jest.Mock).mockResolvedValue('https://weifapp.com/p/x7Kq2m');
    mockConsumeReferrer.mockResolvedValue('ref12345');
    renderHook(() => usePlanLinkCapture());
    await flush();

    expect(mockConsumeReferrer).toHaveBeenCalled();
    expect(takePendingPlanLink()).toMatchObject({ code: 'x7Kq2m', via: 'link' });
  });
});

describe('usePendingPlanLinkOpener', () => {
  it('waits for the launch bloom before opening a queued link', async () => {
    queuePlanLinkUrl('https://weifapp.com/p/x7Kq2m');
    const { rerender } = renderHook(() => usePendingPlanLinkOpener());
    await flush();
    expect(mockOpenPlanLink).not.toHaveBeenCalled();

    mockTransitionComplete = true;
    rerender({});
    await flush();

    expect(mockOpenPlanLink).toHaveBeenCalledTimes(1);
    expect(mockOpenPlanLink.mock.calls[0][0]).toMatchObject({ code: 'x7Kq2m' });
    expect(hasPendingPlanLink()).toBe(false);
  });

  it('opens links that arrive while Main is already showing', async () => {
    mockTransitionComplete = true;
    renderHook(() => usePendingPlanLinkOpener());
    await flush();
    expect(mockOpenPlanLink).not.toHaveBeenCalled();

    act(() => queuePlanLink({ code: 'late1234', via: 'link' }));
    await flush();

    expect(mockOpenPlanLink).toHaveBeenCalledTimes(1);
    expect(mockOpenPlanLink.mock.calls[0][0]).toMatchObject({ code: 'late1234' });
  });
});
