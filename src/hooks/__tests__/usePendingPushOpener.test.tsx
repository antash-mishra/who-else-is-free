import { act, renderHook } from '@testing-library/react-native';

import { openNotification } from '@context/pushRouting';
import { usePendingPushOpener } from '@hooks/usePendingPushOpener';
import { queuePush, resetPendingPushForTests, takePendingPush } from '@navigation/pendingPush';

let mockTransitionComplete = true;
let mockToken: string | null = 'token';
const mockAuthFetch = jest.fn();
const mockSetActiveConversation = jest.fn();
const mockRefreshUnreadCount = jest.fn();

jest.mock('@context/BloomContext', () => ({
  useBloom: () => ({ transitionComplete: mockTransitionComplete }),
}));
jest.mock('@context/AuthContext', () => ({
  useAuth: () => ({ token: mockToken, authFetch: mockAuthFetch }),
}));
jest.mock('@context/ChatContext', () => ({
  useChat: () => ({ setActiveConversation: mockSetActiveConversation }),
}));
jest.mock('@context/NotificationsContext', () => ({
  useNotifications: () => ({ refreshUnreadCount: mockRefreshUnreadCount }),
}));
jest.mock('@context/pushRouting', () => ({
  ...jest.requireActual('@context/pushRouting'),
  openNotification: jest.fn(),
}));
jest.mock('@services/logger', () => ({ logger: { warn: jest.fn() } }));

const mockOpen = openNotification as jest.Mock;
const tap = (id: string) => ({ type: 'chat.message', notificationId: id });
const requestFor = (id: number) =>
  expect.objectContaining({
    request: { notification_ids: [id], mark_handled: true },
    fetchImpl: mockAuthFetch,
  });

const flush = () =>
  act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });

beforeEach(() => {
  jest.clearAllMocks();
  resetPendingPushForTests();
  mockTransitionComplete = true;
  mockToken = 'token';
  mockOpen.mockResolvedValue({ status: 'active', destination: 'chat' });
  mockRefreshUnreadCount.mockResolvedValue(undefined);
});

describe('usePendingPushOpener', () => {
  it('waits for the launch to finish', async () => {
    mockTransitionComplete = false;
    queuePush(tap('5'));
    const view = renderHook(() => usePendingPushOpener());
    await flush();
    expect(mockOpen).not.toHaveBeenCalled();

    mockTransitionComplete = true;
    view.rerender({});
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(1);
    expect(mockOpen).toHaveBeenCalledWith(requestFor(5));
    expect(mockRefreshUnreadCount).toHaveBeenCalledTimes(1);
  });

  it('waits for the session, then opens once however often the token changes', async () => {
    mockToken = null;
    queuePush(tap('5'));
    const view = renderHook(() => usePendingPushOpener());
    await flush();
    expect(mockOpen).not.toHaveBeenCalled();

    mockToken = 'restored';
    view.rerender({});
    await flush();
    mockToken = 'refreshed';
    view.rerender({});
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(1);
    expect(mockOpen).toHaveBeenCalledWith(expect.objectContaining({ token: 'restored' }));
  });

  it('opens only the latest of several taps made before the launch finished', async () => {
    queuePush(tap('5'));
    queuePush(tap('6'));
    renderHook(() => usePendingPushOpener());
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(1);
    expect(mockOpen).toHaveBeenCalledWith(requestFor(6));
  });

  it('opens a tap made while the app is running straight away', async () => {
    renderHook(() => usePendingPushOpener());
    act(() => queuePush(tap('7')));
    expect(mockOpen).toHaveBeenCalledWith(requestFor(7));
    await flush();
  });

  it('drops a push it cannot open and survives a failed resolution', async () => {
    renderHook(() => usePendingPushOpener());
    act(() => queuePush({}));
    expect(mockOpen).not.toHaveBeenCalled();

    mockOpen.mockRejectedValueOnce(new Error('offline'));
    act(() => queuePush(tap('8')));
    await flush();
    expect(mockRefreshUnreadCount).not.toHaveBeenCalled();
    expect(takePendingPush()).toBeNull();
  });
});
