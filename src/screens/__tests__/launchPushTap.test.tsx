/**
 * A push tapped while weif is closed is delivered during the splash, whose exit
 * resets the stack to Main. The tapped screen must open after that and stay.
 */
import { Fragment, type ReactNode, useEffect } from 'react';

import { Alert, Animated, Text } from 'react-native';

import {
  createNavigatorFactory,
  NavigationContainer,
  StackRouter,
  useNavigationBuilder,
} from '@react-navigation/native';
import { act, fireEvent, render } from '@testing-library/react-native';

import { ApiError } from '@api/errors';
import { resolveNotificationAction } from '@api/notifications';
import { BloomProvider, useBloom } from '@context/BloomContext';
import { usePendingPushOpener } from '@hooks/usePendingPushOpener';
import { resetLaunchPushForTests } from '@navigation/launchPush';
import { navigationRef, resetToLogin } from '@navigation/navigationRef';
import { queuePush, resetPendingPushForTests } from '@navigation/pendingPush';
import { queuePlanLink, resetPlanLinksForTests } from '@navigation/planLinks';
import SplashScreen from '@screens/SplashScreen';

jest.mock('@react-navigation/native', () => jest.requireActual('@react-navigation/native'));
const mockUser = { id: 1, profileComplete: true };
let mockHasSession = true;
const mockResolve = resolveNotificationAction as jest.Mock;
const tap = (id: string) => ({ type: 'chat.message', notificationId: id });
const chatAnswer = { status: 'active', destination: 'chat', conversation_id: 9 };
jest.mock('@context/AuthContext', () => ({
  useAuth: () => ({
    user: mockUser,
    token: 'token',
    authFetch: jest.fn(),
    isSigningIn: false,
    hasSession: () => mockHasSession,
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
  resolveNotificationAction: jest.fn(),
}));
jest.mock('expo-secure-store', () => ({
  getItemAsync: jest.fn().mockResolvedValue(null),
  setItemAsync: jest.fn().mockResolvedValue(undefined),
}));
jest.mock('@api/sharedPlan', () => ({
  fetchSharedPlan: jest.fn().mockResolvedValue({ state: 'unavailable' }),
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
const Requests = () => <Text>Requests</Text>;

const advance = async (ms: number) => {
  for (let elapsed = 0; elapsed < ms; elapsed += 50) {
    await act(async () => {
      jest.advanceTimersByTime(50);
    });
  }
};

/** Advances until the splash is replaced, and returns the first screens after it. */
const firstScreens = async (maxMs = 8000) => {
  for (let elapsed = 0; elapsed < maxMs; elapsed += 50) {
    if (routeNames()[0] !== 'Splash') return { names: routeNames(), elapsed };
    await advance(50);
  }
  throw new Error('still on the splash');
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
          <Stack.Screen name="JoinRequest" component={Requests} />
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
    resetLaunchPushForTests();
    mockHasSession = true;
    mockResolve.mockReset().mockResolvedValue(chatAnswer);
    jest.spyOn(Alert, 'alert').mockImplementation(() => undefined);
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

  describe('opening straight from the splash', () => {
    it('shows the chat first, over Main, and asks the server once', async () => {
      queuePush(tap('5'));
      const view = await launch();
      expect((await firstScreens()).names).toEqual(['Main', 'ChatThread']);
      await advance(5000);
      expect(routeNames()).toEqual(['Main', 'ChatThread']);
      expect(mockResolve).toHaveBeenCalledTimes(1);
      view.unmount();
    });

    it('does not lengthen the splash when the answer is quick or there is no tap', async () => {
      const plain = await launch();
      const { elapsed } = await firstScreens();
      plain.unmount();
      queuePush(tap('5'));
      const view = await launch();
      expect((await firstScreens()).elapsed).toBe(elapsed);
      view.unmount();
    });

    it('raises the requests sheet over the chat once the launch has finished', async () => {
      mockResolve.mockResolvedValue({
        status: 'active',
        destination: 'join_requests',
        group_type: 'Group',
        conversation_id: 9,
        event_id: 4,
      });
      queuePush(tap('5'));
      const view = await launch();
      expect((await firstScreens()).names).toEqual(['Main', 'ChatThread']);
      await advance(5000);
      expect(routeNames()).toEqual(['Main', 'ChatThread', 'JoinRequest']);
      view.unmount();
    });

    it('stops waiting for a slow answer, then opens it from Main without asking again', async () => {
      let answer: (value: unknown) => void = () => undefined;
      mockResolve.mockReturnValue(new Promise((resolve) => (answer = resolve)));
      queuePush(tap('5'));
      const view = await launch();
      const { names, elapsed } = await firstScreens();
      expect(names).toEqual(['Main']);
      expect(elapsed).toBeLessThanOrEqual(4000);
      await advance(1000);
      await act(async () => answer(chatAnswer));
      await advance(500);
      expect(routeNames()).toEqual(['Main', 'ChatThread']);
      expect(mockResolve).toHaveBeenCalledTimes(1);
      view.unmount();
    });

    it('opens Main and says so when the answer fails', async () => {
      mockResolve.mockRejectedValue(new TypeError('Network request failed'));
      queuePush(tap('5'));
      const view = await launch();
      expect((await firstScreens()).names).toEqual(['Main']);
      expect(Alert.alert).not.toHaveBeenCalled();
      await advance(5000);
      expect(routeNames()).toEqual(['Main']);
      expect(Alert.alert).toHaveBeenCalledTimes(1);
      view.unmount();
    });

    it('opens Main for a plan that is gone', async () => {
      mockResolve.mockRejectedValue(new ApiError('x', 404));
      queuePush(tap('5'));
      const view = await launch();
      await advance(6000);
      expect(routeNames()).toEqual(['Main']);
      expect(Alert.alert).toHaveBeenCalledWith(
        "Couldn't open this notification",
        'It is no longer available.',
      );
      view.unmount();
    });

    it('opens a waiting tap although a rejected session ended the splash early', async () => {
      const view = await launch();
      await advance(300);
      await act(async () => {
        resetToLogin();
      });
      await advance(1000);
      await act(async () => {
        queuePush(tap('5'));
      });
      await advance(1000);
      expect(routeNames()).toEqual(['Main', 'ChatThread']);
      view.unmount();
    });

    it('opens Main when the session ended after the answer came', async () => {
      queuePush(tap('5'));
      const view = await launch();
      await advance(1000);
      mockHasSession = false;
      expect((await firstScreens()).names).toEqual(['Main']);
      view.unmount();
    });

    it('leaves the first screen to a plan link opened along with it', async () => {
      queuePush(tap('5'));
      queuePlanLink({ code: 'abcd1234', via: 'link' });
      const view = await launch();
      expect((await firstScreens()).names).toEqual(['Main']);
      view.unmount();
      resetPlanLinksForTests();
    });

    it('follows the newest of two taps', async () => {
      mockResolve
        .mockResolvedValueOnce({ status: 'active', destination: 'event_details', event_id: 4 })
        .mockResolvedValueOnce(chatAnswer);
      queuePush(tap('5'));
      const view = await launch();
      await advance(200);
      await act(async () => {
        queuePush(tap('6'));
      });
      expect((await firstScreens()).names).toEqual(['Main', 'ChatThread']);
      view.unmount();
    });
  });
});
