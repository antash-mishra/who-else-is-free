import { getInitialNotification, onNotificationOpenedApp } from '@react-native-firebase/messaging';
import { act, render } from '@testing-library/react-native';

import { resetPendingPushForTests, takePendingPush } from '@navigation/pendingPush';

import { PushProvider } from '../PushContext';

let mockToken: string | null = null;

jest.mock('@context/AuthContext', () => ({
  useAuth: () => ({ user: null, token: mockToken }),
}));
jest.mock('@context/ChatContext', () => ({
  useChat: () => ({ activeConversationId: null }),
}));
jest.mock('@context/NotificationsContext', () => ({
  useNotifications: () => ({ refreshUnreadCount: jest.fn().mockResolvedValue(undefined) }),
}));

const flush = () =>
  act(async () => {
    for (let i = 0; i < 6; i += 1) await Promise.resolve();
  });

describe('PushContext notification taps', () => {
  beforeEach(() => {
    resetPendingPushForTests();
    mockToken = null;
    (getInitialNotification as jest.Mock).mockReset().mockResolvedValue(null);
    (onNotificationOpenedApp as jest.Mock).mockReset().mockReturnValue(jest.fn());
  });

  it('keeps the launch tap when the session is restored or refreshed afterwards', async () => {
    const data = { type: 'chat.message', notificationId: '5' };
    (getInitialNotification as jest.Mock).mockResolvedValueOnce({ data });
    const view = render(<PushProvider>{null}</PushProvider>);
    await flush();
    expect(getInitialNotification).toHaveBeenCalledTimes(1);
    mockToken = 'restored';
    view.rerender(<PushProvider>{null}</PushProvider>);
    await flush();

    expect(getInitialNotification).toHaveBeenCalledTimes(1);
    expect(takePendingPush()).toEqual(data);
  });

  it('queues a tap made while the app was in the background', async () => {
    render(<PushProvider>{null}</PushProvider>);
    await flush();
    const onOpened = (onNotificationOpenedApp as jest.Mock).mock.calls[0][1];
    onOpened({ data: { type: 'chat.message', notificationId: '6' } });
    expect(takePendingPush()).toEqual({ type: 'chat.message', notificationId: '6' });
  });

  it('ignores a tap Firebase delivers again, but not a new one', async () => {
    const message = { messageId: 'a', data: { type: 'chat.message', notificationId: '6' } };
    const first = render(<PushProvider>{null}</PushProvider>);
    await flush();
    const onOpened = (onNotificationOpenedApp as jest.Mock).mock.calls[0][1];
    onOpened(message);
    expect(takePendingPush()).toEqual(message.data);
    first.unmount();

    // Android keeps that tap as the launch notification for a rebuilt activity.
    (getInitialNotification as jest.Mock).mockResolvedValueOnce(message);
    render(<PushProvider>{null}</PushProvider>);
    await flush();
    expect(takePendingPush()).toBeNull();

    onOpened({ messageId: 'b', data: { type: 'chat.message', notificationId: '7' } });
    expect(takePendingPush()).toEqual({ type: 'chat.message', notificationId: '7' });
  });

  describe('when Android rebuilds the screen in the same process', () => {
    // As in React Native Firebase: a tap on a running app is also kept as the
    // launch notification, and hides the tap that started the rebuilt screen.
    const older = { messageId: 'a', data: { type: 'chat.message', notificationId: '6' } };
    const newer = { messageId: 'b', data: { type: 'chat.message', notificationId: '7' } };

    const tapThenClose = async () => {
      const first = render(<PushProvider>{null}</PushProvider>);
      await flush();
      act(() => (onNotificationOpenedApp as jest.Mock).mock.calls[0][1](older));
      expect(takePendingPush()).toEqual(older.data);
      first.unmount();
    };

    it('opens the tap that started it, not the leftover one', async () => {
      await tapThenClose();
      (getInitialNotification as jest.Mock)
        .mockResolvedValueOnce(older)
        .mockResolvedValueOnce(newer);
      render(<PushProvider>{null}</PushProvider>);
      await flush();
      expect(takePendingPush()).toEqual(newer.data);
    });

    it('opens nothing when started from the app icon', async () => {
      await tapThenClose();
      (getInitialNotification as jest.Mock).mockResolvedValueOnce(older);
      render(<PushProvider>{null}</PushProvider>);
      await flush();
      expect(takePendingPush()).toBeNull();
    });

    it('stops asking when the same notification keeps coming back', async () => {
      await tapThenClose();
      (getInitialNotification as jest.Mock).mockClear().mockResolvedValue(older);
      render(<PushProvider>{null}</PushProvider>);
      await flush();
      expect(takePendingPush()).toBeNull();
      expect(getInitialNotification).toHaveBeenCalledTimes(2);
    });
  });
});
