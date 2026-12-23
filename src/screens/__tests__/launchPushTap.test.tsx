/**
 * A push tapped while weif is closed is delivered during the splash, whose exit
 * resets the stack to Main. The tapped screen must open after that and stay.
 */
import { Fragment, type ReactNode, useEffect } from 'react';

import { Animated, Text } from 'react-native';

import {
  createNavigatorFactory,
  NavigationContainer,
  StackRouter,
  useNavigationBuilder,
} from '@react-navigation/native';
import { act, fireEvent, render } from '@testing-library/react-native';

import { BloomProvider, useBloom } from '@context/BloomContext';
import { usePendingPushOpener } from '@hooks/usePendingPushOpener';
import { navigationRef } from '@navigation/navigationRef';
import { queuePush, resetPendingPushForTests } from '@navigation/pendingPush';
import SplashScreen from '@screens/SplashScreen';

jest.mock('@react-navigation/native', () => jest.requireActual('@react-navigation/native'));
const mockUser = { id: 1, profileComplete: true };
jest.mock('@context/AuthContext', () => ({
  useAuth: () => ({
    user: mockUser,
    token: 'token',
    authFetch: jest.fn(),
    isSigningIn: false,
    hasSession: () => true,
  }),
}));
jest.mock('@context/ChatContext', () => {
  const setActiveConversation = jest.fn();
  return { useChat: () => ({ setActiveConversation }) };
});
jest.mock('@context/NotificationsContext', () => {
  const refreshUnreadCount = jest.fn().mockResolvedValue(undefined);
  return { useNotifications: () => ({ refreshUnreadCount }) };
});
jest.mock('@api/notifications', () => ({
  resolveNotificationAction: jest.fn().mockResolvedValue({
    status: 'active',
    destination: 'chat',
    conversation_id: 9,
  }),
}));
jest.mock('expo-secure-store', () => ({
  getItemAsync: jest.fn().mockResolvedValue(null),
  setItemAsync: jest.fn().mockResolvedValue(undefined),
}));
jest.mock('expo-splash-screen', () => ({ hideAsync: jest.fn().mockResolvedValue(undefined) }));

type NavigatorProps = { initialRouteName: string; children: ReactNode };

// The real stack router without native stack views, which Jest cannot render.
const PlainStack = ({ initialRouteName, children }: NavigatorProps) => {
  const { state, descriptors, NavigationContent } = useNavigationBuilder(StackRouter, {
    initialRouteName,
    children,
  });
  return (
    <NavigationContent>
      {state.routes.map((route) => (
        <Fragment key={route.key}>{descriptors[route.key].render()}</Fragment>
      ))}
    </NavigationContent>
  );
};
const Stack = createNavigatorFactory(PlainStack)();

const Main = () => {
  const { signalReady } = useBloom();
  usePendingPushOpener();
  useEffect(() => signalReady(), [signalReady]);
  return <Text>Main</Text>;
};
const Chat = () => <Text>Chat</Text>;

const advance = async (ms: number) => {
  for (let elapsed = 0; elapsed < ms; elapsed += 50) {
    await act(async () => {
      jest.advanceTimersByTime(50);
    });
  }
};

const routeNames = () => navigationRef.getRootState().routes.map((route) => route.name);

const launch = async () => {
  const view = render(
    <BloomProvider>
      <NavigationContainer ref={navigationRef}>
        <Stack.Navigator initialRouteName="Splash">
          <Stack.Screen name="Splash" component={SplashScreen} />
          <Stack.Screen name="Main" component={Main} />
          <Stack.Screen name="ChatThread" component={Chat} />
        </Stack.Navigator>
      </NavigationContainer>
    </BloomProvider>,
  );
  await act(async () => {
    fireEvent(view.getByTestId('splash-container'), 'layout', {});
  });
  return view;
};

describe('push tapped while the app was closed', () => {
  beforeEach(() => {
    resetPendingPushForTests();
    // Native-driver animations never finish in Jest; the splash waits for them to leave.
    jest.spyOn(Animated, 'timing').mockImplementation(
      (_value, config) =>
        ({
          start: (done?: (result: { finished: boolean }) => void) => {
            setTimeout(() => done?.({ finished: true }), config.duration ?? 0);
          },
          stop: jest.fn(),
          reset: jest.fn(),
        }) as unknown as Animated.CompositeAnimation,
    );
    jest.spyOn(Animated, 'parallel').mockImplementation(
      (animations) =>
        ({
          start: () => animations.forEach((animation) => animation.start()),
          stop: jest.fn(),
          reset: jest.fn(),
        }) as unknown as Animated.CompositeAnimation,
    );
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('ends on Main without a tap', async () => {
    const view = await launch();
    await advance(5000);
    expect(routeNames()).toEqual(['Main']);
    view.unmount();
  });

  it.each([500, 1500, 4000])('keeps the chat open for a tap delivered at %i ms', async (at) => {
    const view = await launch();
    await advance(at);
    await act(async () => {
      queuePush({ type: 'chat.message', notificationId: '5' });
    });
    await advance(5000);
    expect(routeNames()).toEqual(['Main', 'ChatThread']);
    view.unmount();
  });

  it('opens a second tap after the screen was closed but the app kept running', async () => {
    const first = await launch();
    await advance(5000);
    await act(async () => queuePush({ type: 'chat.message', notificationId: '5' }, 'a'));
    await advance(1000);
    expect(routeNames()).toEqual(['Main', 'ChatThread']);
    first.unmount();

    const second = await launch();
    await act(async () => {
      queuePush({ type: 'chat.message', notificationId: '6' }, 'b');
    });
    await advance(6000);
    expect(routeNames()).toEqual(['Main', 'ChatThread']);
    second.unmount();
  });
});
