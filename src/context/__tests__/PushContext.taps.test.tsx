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
    await Promise.resolve();
    await Promise.resolve();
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
});
