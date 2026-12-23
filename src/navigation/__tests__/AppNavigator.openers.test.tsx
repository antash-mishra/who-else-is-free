/** Main must mount the openers: without them, tapped links and notifications do nothing. */
import type { ComponentType, ReactNode } from 'react';

import { act, render } from '@testing-library/react-native';

import { usePendingPushOpener } from '@hooks/usePendingPushOpener';
import { usePendingPlanLinkOpener } from '@hooks/usePlanLinks';

import AppNavigator from '../AppNavigator';

jest.mock('@hooks/usePendingPushOpener', () => ({ usePendingPushOpener: jest.fn() }));
jest.mock('@hooks/usePlanLinks', () => ({ usePendingPlanLinkOpener: jest.fn() }));
jest.mock('@hooks/usePrepareCreateEvent', () => ({ usePrepareCreateEvent: jest.fn() }));
jest.mock('@components/sheets', () => ({
  ...jest.requireActual('@components/sheets'),
  BottomSheetHostProvider: ({ children }: { children: ReactNode }) => children,
}));
jest.mock('@react-navigation/native', () => ({
  ...jest.requireActual('@react-navigation/native'),
  NavigationContainer: ({
    children,
    onStateChange,
  }: {
    children: ReactNode;
    onStateChange: (state: unknown) => void;
  }) => {
    mockOnStateChange = onStateChange;
    return children;
  },
}));
// Renders only the screen under test; native stacks and tabs do not run in Jest.
let mockScreen = 'Main';
let mockOnStateChange: (state: unknown) => void = () => undefined;
type ScreenOptions = (props: { route: { name: string } }) => { animation?: string };
let mockScreenOptions: ScreenOptions = () => ({});
jest.mock('@react-navigation/stack', () => ({
  ...jest.requireActual('@react-navigation/stack'),
  createStackNavigator: () => ({
    Navigator: ({
      children,
      screenOptions,
    }: {
      children: ReactNode;
      screenOptions: ScreenOptions;
    }) => {
      mockScreenOptions = screenOptions;
      return children;
    },
    Group: ({ children }: { children: ReactNode }) => children,
    Screen: ({ name, component: Component }: { name: string; component?: ComponentType }) =>
      name === mockScreen && Component ? <Component /> : null,
  }),
}));
jest.mock('@react-navigation/bottom-tabs', () => ({
  ...jest.requireActual('@react-navigation/bottom-tabs'),
  createBottomTabNavigator: () => ({ Navigator: () => null, Screen: () => null }),
}));
jest.mock('@screens/AdminSupportInboxScreen', () => () => null);
jest.mock('@screens/AdminSupportSubmissionScreen', () => () => null);
jest.mock('@screens/ChatThreadScreen', () => () => null);
jest.mock('@screens/CreateEventScreen', () => () => null);
jest.mock('@screens/EditProfileScreen', () => () => null);
jest.mock('@screens/EventDetailsScreen', () => () => null);
jest.mock('@screens/GoogleSignIn', () => () => null);
jest.mock('@screens/HelpContactScreen', () => () => null);
jest.mock('@screens/HelpFAQScreen', () => () => null);
jest.mock('@screens/HelpFeedbackScreen', () => () => null);
jest.mock('@screens/HelpScreen', () => () => null);
jest.mock('@screens/HomeScreen', () => () => null);
jest.mock('@screens/MessagesScreen', () => () => null);
jest.mock('@screens/MyEventsScreen', () => () => null);
jest.mock('@screens/NotificationsScreen', () => () => null);
jest.mock('@screens/OnboardingScreen', () => () => null);
jest.mock('@screens/OneToOneHubScreen', () => () => null);
jest.mock('@screens/PastEventsScreen', () => () => null);
jest.mock('@screens/PrivacyPolicyScreen', () => () => null);
jest.mock('@screens/ProfileScreen', () => () => null);
jest.mock('@screens/SplashScreen', () => () => null);
jest.mock('@navigation/SheetRoutes', () => ({
  EventDetailsOverlaySheet: () => null,
  JoinRequestSheet: () => null,
}));

describe('pending openers', () => {
  beforeEach(() => jest.clearAllMocks());

  it('run in Main', () => {
    mockScreen = 'Main';
    render(<AppNavigator />);
    expect(usePendingPushOpener).toHaveBeenCalled();
    expect(usePendingPlanLinkOpener).toHaveBeenCalled();
  });

  it('do not run during the splash', () => {
    mockScreen = 'Splash';
    render(<AppNavigator />);
    expect(usePendingPushOpener).not.toHaveBeenCalled();
  });
});

describe('a screen opened straight from the splash', () => {
  const animationOf = (name: string) => mockScreenOptions({ route: { name } }).animation;

  it('has no opening slide, but slides normally as soon as the splash is gone', () => {
    mockScreen = 'Splash';
    render(<AppNavigator />);
    expect(animationOf('ChatThread')).toBe('none');
    expect(animationOf('Onboarding')).toBeUndefined();

    act(() => mockOnStateChange({ routes: [{ name: 'Main' }, { name: 'ChatThread' }] }));
    expect(animationOf('ChatThread')).toBeUndefined();
  });
});
