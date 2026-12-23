import { Alert } from 'react-native';

import { act, renderHook } from '@testing-library/react-native';

import { ApiError } from '@api/errors';
import { openNotification } from '@context/pushRouting';
import { usePendingPushOpener } from '@hooks/usePendingPushOpener';
import {
  isPushTapUnsettled,
  queuePush,
  resetPendingPushForTests,
  takePendingPush,
} from '@navigation/pendingPush';

let mockTransitionComplete = true;
let mockToken: string | null = 'token';
let mockIsSigningIn = false;
let mockProfileComplete = true;
let mockHasSession = true;
let mockRoutes = ['Main'];
const mockAuthFetch = jest.fn();
const mockSetActiveConversation = jest.fn();
const mockRefreshUnreadCount = jest.fn();

jest.mock('@context/BloomContext', () => ({
  useBloom: () => ({ transitionComplete: mockTransitionComplete }),
}));
jest.mock('@context/AuthContext', () => ({
  useAuth: () => ({
    token: mockToken,
    authFetch: mockAuthFetch,
    isSigningIn: mockIsSigningIn,
    hasSession: () => mockHasSession,
    user: mockToken ? { id: 1, profileComplete: mockProfileComplete } : null,
  }),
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
jest.mock('@navigation/navigationRef', () => ({
  navigationRef: { getRootState: () => ({ routes: mockRoutes.map((name) => ({ name })) }) },
}));
jest.mock('@services/logger', () => ({ logger: { warn: jest.fn() } }));

const mockOpen = openNotification as jest.Mock;
const CONNECTION_MESSAGE = 'Check your connection and try again.';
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
  mockIsSigningIn = false;
  mockProfileComplete = true;
  mockHasSession = true;
  mockRoutes = ['Main'];
  jest.spyOn(Alert, 'alert').mockImplementation(() => undefined);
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

  it('waits until sign-in has finished, although the token is already set', async () => {
    mockIsSigningIn = true;
    queuePush(tap('5'));
    const view = renderHook(() => usePendingPushOpener());
    await flush();
    expect(mockOpen).not.toHaveBeenCalled();

    mockIsSigningIn = false;
    view.rerender({});
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(1);
  });

  it('opens for a member on Main who skipped profile setup by creating a plan', async () => {
    mockProfileComplete = false;
    queuePush(tap('5'));
    renderHook(() => usePendingPushOpener());
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(1);
  });

  it('keeps the tap when sign-in has moved on to onboarding meanwhile', async () => {
    let finish: (value: unknown) => void = () => undefined;
    mockOpen.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    queuePush(tap('5'));
    const view = renderHook(() => usePendingPushOpener());
    const { canRoute } = mockOpen.mock.calls[0][0];
    expect(canRoute()).toBe(true);

    mockRoutes = ['Onboarding'];
    view.unmount();
    expect(canRoute()).toBe(false);
    finish({ status: 'active', destination: 'chat' });
    await flush();
    expect(takePendingPush()).toEqual(tap('5'));
  });

  it('lets a newer tap win over a slower older one', async () => {
    let failOlder: (error: Error) => void = () => undefined;
    mockOpen.mockReturnValueOnce(new Promise((_resolve, reject) => (failOlder = reject)));
    renderHook(() => usePendingPushOpener());
    act(() => queuePush(tap('5')));
    act(() => queuePush(tap('6')));
    expect(mockOpen.mock.calls[0][0].canRoute()).toBe(false);
    expect(mockOpen.mock.calls[1][0].canRoute()).toBe(true);

    failOlder(new TypeError('Network request failed'));
    await flush();
    expect(Alert.alert).not.toHaveBeenCalled();
    expect(takePendingPush()).toBeNull();
  });

  it('asks to sign in, and keeps the tap, when the session has ended', async () => {
    const view = renderHook(() => usePendingPushOpener());
    mockOpen.mockImplementationOnce(async () => {
      mockHasSession = false;
      mockToken = null;
      view.rerender({});
      throw new ApiError('x', 401);
    });
    act(() => queuePush(tap('8')));
    await flush();
    expect(Alert.alert).toHaveBeenCalledTimes(1);
    expect(Alert.alert).toHaveBeenCalledWith(
      "You've been signed out",
      'Sign in to open this notification.',
    );
    expect(isPushTapUnsettled()).toBe(true);

    mockHasSession = true;
    mockToken = 'new';
    view.rerender({});
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(2);
  });

  it('counts a tap as unsettled until it has opened', async () => {
    let finish: (value: unknown) => void = () => undefined;
    mockOpen.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    queuePush(tap('5'));
    expect(isPushTapUnsettled()).toBe(true);
    renderHook(() => usePendingPushOpener());
    expect(takePendingPush()).toBeNull();
    expect(isPushTapUnsettled()).toBe(true);

    finish({ status: 'active', destination: 'chat' });
    await flush();
    expect(isPushTapUnsettled()).toBe(false);
  });

  it.each([
    ['offline', new TypeError('Network request failed')],
    ['a session that could not be refreshed', new ApiError('x', 401)],
    ['a server error', new ApiError('x', 500), 'Something went wrong. Please try again.'],
  ])('offers to try again after %s', async (_name, error, message = CONNECTION_MESSAGE) => {
    renderHook(() => usePendingPushOpener());
    mockOpen.mockRejectedValueOnce(error);
    act(() => queuePush(tap('8')));
    await flush();
    expect(mockRefreshUnreadCount).not.toHaveBeenCalled();
    expect(isPushTapUnsettled()).toBe(false);
    expect(Alert.alert).toHaveBeenCalledWith("Couldn't open this notification", message, [
      { text: 'Not now', style: 'cancel' },
      { text: 'Try again', onPress: expect.any(Function) },
    ]);

    const buttons = (Alert.alert as jest.Mock).mock.calls[0][2];
    act(() => buttons[1].onPress());
    await flush();
    expect(mockOpen).toHaveBeenCalledTimes(2);
    expect(mockOpen).toHaveBeenLastCalledWith(requestFor(8));
  });

  it('does not offer a retry for a notification that is gone', async () => {
    renderHook(() => usePendingPushOpener());
    mockOpen.mockRejectedValueOnce(new ApiError('x', 404));
    act(() => queuePush(tap('8')));
    await flush();
    expect(Alert.alert).toHaveBeenCalledWith(
      "Couldn't open this notification",
      'It is no longer available.',
    );
  });

  it('stays quiet when only the unread count fails to refresh', async () => {
    mockRefreshUnreadCount.mockRejectedValueOnce(new Error('offline'));
    renderHook(() => usePendingPushOpener());
    act(() => queuePush(tap('8')));
    await flush();
    expect(Alert.alert).not.toHaveBeenCalled();
  });

  it('drops a push that says nothing about where to go', () => {
    renderHook(() => usePendingPushOpener());
    act(() => queuePush({}));
    expect(mockOpen).not.toHaveBeenCalled();
    expect(isPushTapUnsettled()).toBe(false);
  });
});
